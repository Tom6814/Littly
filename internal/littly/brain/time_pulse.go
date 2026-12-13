package brain

import (
	"fmt"
	"time"
)

// TimePulseMinGap is the first humanly noticeable gap worth surfacing. It is
// a threshold for context availability, not a schedule for mechanical time
// announcements.
const TimePulseMinGap = 15 * time.Minute

// TimePulse renders a conversation gap as lived time rather than as a machine
// timestamp. Both instants are supplied by the caller, so tests can use a
// virtual clock and background work never becomes a human conversational tick.
func TimePulse(previous, current time.Time) string {
	if previous.IsZero() || current.IsZero() || !current.After(previous) {
		return ""
	}
	gap := current.Sub(previous)
	if gap < TimePulseMinGap {
		return ""
	}
	if gap < 45*time.Minute {
		return "距离你们上次说话过了一会儿。"
	}
	if gap < 90*time.Minute {
		return "距离你们上次说话已经过去一个小时左右。"
	}
	if gap < 6*time.Hour {
		return "距离你们上次说话已经过去几个小时。"
	}
	if gap < 24*time.Hour {
		hours := int(gap.Hours() + 0.5)
		return fmt.Sprintf("距离你们上次说话已经过去 %d 小时左右。", hours)
	}
	if gap < 48*time.Hour {
		return "距离你们上次说话已经过了一天左右。"
	}
	days := int(gap.Hours() / 24)
	if days < 30 {
		return fmt.Sprintf("距离你们上次说话已经过了 %d 天。", days)
	}
	months := days / 30
	if months == 1 {
		return "距离你们上次说话已经过了一个多月。"
	}
	return "距离你们上次说话已经过了几个月。"
}

// CurrentTimeText is the compact authoritative "now" fact. It belongs in the
// dynamic context tail, never in the cache-stable identity prefix.
func CurrentTimeText(now time.Time) string {
	if now.IsZero() {
		return ""
	}
	zone := now.Location().String()
	if zone == "Local" {
		zone = now.Format("MST")
	}
	return fmt.Sprintf("现在是 %s（%s）。", now.Format("2006年1月2日 15:04"), zone)
}
