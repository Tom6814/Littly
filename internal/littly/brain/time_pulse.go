package brain

import (
	"fmt"
	"time"
)

// TimePulse renders a long conversation gap as lived time rather than as a
// machine timestamp. Both instants are supplied by the caller, so tests can
// use a virtual clock.
func TimePulse(previous, current time.Time) string {
	if previous.IsZero() || current.IsZero() || !current.After(previous) {
		return ""
	}
	gap := current.Sub(previous)
	if gap < 6*time.Hour {
		return ""
	}
	if gap < 24*time.Hour {
		return fmt.Sprintf("距离你们上次说话已经过了 %d 小时。", int(gap.Hours()))
	}
	days := int(gap.Hours() / 24)
	if days == 1 {
		return "距离你们上次说话已经过了一天。"
	}
	if days < 30 {
		return fmt.Sprintf("距离你们上次说话已经过了 %d 天。", days)
	}
	months := days / 30
	if months == 1 {
		return "距离你们上次说话已经过了一个多月。"
	}
	return fmt.Sprintf("距离你们上次说话已经过了几个月。")
}
