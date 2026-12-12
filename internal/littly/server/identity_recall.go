package server

import (
	"context"
	"strings"

	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/social"
)

// aliasingRecaller applies verified account bindings at read time. Historical
// events keep their original stable stranger pseudo-id as immutable evidence;
// only a later verified binding may collapse that pseudo-id into the person.
type aliasingRecaller struct {
	base   memory.RecallSource
	social social.Store
}

func (r aliasingRecaller) Recall(ctx context.Context, query memory.RecallQuery) ([]memory.RecallItem, error) {
	if r.social != nil && strings.TrimSpace(query.Viewer.PeopleID) != "" {
		accounts, err := r.social.AccountsForPerson(ctx, query.InstanceID, query.Viewer.PeopleID)
		if err != nil {
			return nil, err
		}
		for _, account := range accounts {
			if !account.Verified {
				continue
			}
			alias := stableAPIID("external", account.Channel+"\x00"+account.ExternalID)
			if !hasString(query.Viewer.AliasIDs, alias) {
				query.Viewer.AliasIDs = append(query.Viewer.AliasIDs, alias)
			}
		}
	}
	return r.base.Recall(ctx, query)
}

func hasString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
