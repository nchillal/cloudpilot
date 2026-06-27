package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/session"
)

var readOnlyBannerStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#f9e2af")). // yellow
	Border(lipgloss.NormalBorder(), false, false, true, false).
	BorderForeground(lipgloss.Color("#585b70")).
	Padding(0, 1)

// writeActionPrefixes are IAM action prefixes that imply mutating capability.
// If none of these are present in IAMCaps with a true value, the user is
// considered read-only and the banner is shown.
var writeActionPrefixes = []string{
	"ec2:Reboot", "ec2:Stop", "ec2:Start", "ec2:Terminate",
	"rds:Reboot", "rds:Failover",
	"lambda:Update",
	"eks:Update",
	"cloudformation:Delete", "cloudformation:Cancel", "cloudformation:Continue",
	"elasticloadbalancing:Deregister",
	"guardduty:Archive", "guardduty:Update",
	"route53:Change",
	"secretsmanager:Rotate",
	"sns:Publish",
	"sqs:PurgeQueue",
}

// RenderReadOnlyBanner returns a non-empty banner string for two cases:
//
//   - s.IAMCaps == nil (Simulate* itself failed or not called yet): "IAM detection
//     unavailable" — permissive mode; per-action failures will surface at execute
//     time (spec §8.2 row 3).
//   - s.IAMCaps non-nil but contains no write capability: "Read-only profile" with
//     an aws sts assume-role suggestion (spec §5.4).
//
// Returns empty string when at least one write action is allowed.
func RenderReadOnlyBanner(s *session.State, width int) string {
	if s == nil {
		return ""
	}
	style := readOnlyBannerStyle
	if width > 0 {
		style = style.Width(width)
	}

	if s.IAMCaps == nil {
		return style.Render(
			"IAM detection unavailable — action gating is permissive; failures will surface at execute time.",
		)
	}
	for action, allowed := range s.IAMCaps {
		if !allowed {
			continue
		}
		for _, prefix := range writeActionPrefixes {
			if strings.HasPrefix(action, prefix) {
				return "" // user has at least one write action; no banner
			}
		}
	}
	return style.Render(fmt.Sprintf(
		"Read-only profile detected. To enable write actions:\n  aws sts assume-role --role-arn <arn> --role-session-name cloudpilot --profile %s",
		s.Profile,
	))
}
