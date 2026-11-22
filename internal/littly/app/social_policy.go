package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// Account writes retain the owner's standing authorization. A durable rolling
// budget limits runaway loops without introducing per-operation approvals.
func (s *Service) socialWrite(ctx context.Context, platform, action, target, script string) (map[string]any, error) {
	if allowed, explicit := s.Config().Channels.Connections[platform].Credentials["allow_writes"].(bool); explicit && !allowed {
		return nil, fmt.Errorf("social account writes disabled")
	}
	// Resolve the signed-in identity from a platform-owned endpoint, never from
	// model input. Fail closed when the browser cannot establish account scope.
	identityScript := `const r=await fetch('https://api.bilibili.com/x/web-interface/nav',{credentials:'include'});const d=await r.json();return d.code===0&&d.data?.isLogin?{id:String(d.data.mid)}:{};`
	identityURL := "https://www.bilibili.com"
	if platform == "x" {
		identityURL = "https://x.com/home"
		identityScript = `const a=document.querySelector('[data-testid="AppTabBar_Profile_Link"]');return a?.getAttribute('href')?{id:a.getAttribute('href')}:{};`
	}
	identity, err := s.BrowserEval(ctx, identityURL, identityScript, false)
	if err != nil {
		return nil, err
	}
	m, _ := identity["result"].(map[string]any)
	account, _ := m["id"].(string)
	if strings.TrimSpace(account) == "" {
		return nil, fmt.Errorf("social account identity unavailable")
	}
	key := fmt.Sprintf("%s:%x", platform, sha256.Sum256([]byte(account)))
	err = s.reserveSocialWrite(key, action)
	if err != nil {
		return nil, err
	}
	return s.performSocialWrite(ctx, platform, action, target, account, script)
}

func (s *Service) reserveSocialWrite(key, action string) error {
	return s.st.Mutate(func(st *store.State) error {
		const metaKey = "social_write_quota_v1"
		quotas := map[string][]time.Time{}
		if raw, exists := st.Meta[metaKey]; exists {
			encoded, err := json.Marshal(raw)
			if err != nil || json.Unmarshal(encoded, &quotas) != nil || quotas == nil {
				return fmt.Errorf("social account quota state invalid")
			}
		} else {
			// Seed once from recent legacy events during upgrade. Subsequent
			// decisions never depend on the bounded audit history.
			for _, e := range st.Events {
				if e.Kind == "social_write" {
					quotas[e.Detail] = append(quotas[e.Detail], e.At)
				}
			}
		}
		now := time.Now().UTC()
		cutoff := now.Add(-time.Hour)
		for account, timestamps := range quotas {
			active := make([]time.Time, 0, len(timestamps))
			for _, at := range timestamps {
				if at.IsZero() {
					return fmt.Errorf("social account quota state invalid")
				}
				// Keep future timestamps after a clock rollback: it must not
				// create extra write allowance.
				if at.After(cutoff) {
					active = append(active, at)
				}
			}
			if len(active) == 0 {
				delete(quotas, account)
			} else {
				quotas[account] = active
			}
		}
		if len(quotas[key]) >= 5 {
			return fmt.Errorf("social account hourly write limit reached")
		}
		quotas[key] = append(quotas[key], now)
		st.Meta[metaKey] = quotas
		s.st.AppendEvent(st, "social_write", action, key, "", "")
		return nil
	})
}

func (s *Service) performSocialWrite(ctx context.Context, platform, action, target, account, script string) (map[string]any, error) {
	// Recheck identity in the actual write tab so an account switch between the
	// probe and the operation cannot silently change the authorization scope.
	check := `const accountResponse=await fetch('https://api.bilibili.com/x/web-interface/nav',{credentials:'include'});const accountData=await accountResponse.json();if(accountData.code!==0||!accountData.data?.isLogin||String(accountData.data.mid)!==` + jsQuote(account) + `)return {ok:false,status:'rejected',code:'social.account_changed'};`
	if platform == "x" {
		check = `if(document.querySelector('[data-testid="AppTabBar_Profile_Link"]')?.getAttribute('href')!==` + jsQuote(account) + `)return {ok:false,status:'rejected',code:'social.account_changed'};`
	}
	out, err := s.BrowserEval(ctx, target, check+script, false)
	status := "unknown"
	if err == nil {
		if result, ok := out["result"].(map[string]any); ok {
			if v, ok := result["status"].(string); ok {
				status = v
			}
		}
	}
	_ = s.st.Mutate(func(st *store.State) error {
		s.st.AppendEvent(st, "social_result", platform+":"+action, status, "", "")
		return nil
	})
	return out, err
}

func socialResult(out map[string]any) (string, error) {
	result, ok := out["result"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("invalid social response")
	}
	confirmed, _ := result["ok"].(bool)
	if confirmed && result["status"] == nil {
		// Legacy Bilibili adapters expose API acknowledgement, not visibility proof.
		result["status"] = "api_confirmed"
		result["visibility_verified"] = false
	}
	if !confirmed && result["status"] == nil {
		result["status"] = "rejected"
	}
	b, err := json.Marshal(result)
	return string(b), err
}
