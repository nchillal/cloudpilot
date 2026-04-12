package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// layoutChrome is the number of lines consumed by the breadcrumb + footer.
const layoutChrome = 2

// renderPanel wraps content in a bordered box with an optional title.
func renderPanel(title, content string, width int, focused bool) string {
	style := panelBorderStyle
	if focused {
		style = panelActiveBorderStyle
	}
	if width > 2 {
		style = style.Width(width - 2) // subtract border chars
	}

	if title != "" {
		titleRendered := panelTitleStyle.Render(title)
		style = style.BorderTop(true)
		return titleRendered + "\n" + style.Render(content)
	}
	return style.Render(content)
}

// renderBreadcrumb renders a navigation path like: cloudpilot > profile > region > EC2
func renderBreadcrumb(segments ...string) string {
	if len(segments) == 0 {
		return ""
	}
	sep := breadcrumbSepStyle.Render(" > ")
	var parts []string
	for i, seg := range segments {
		if i == len(segments)-1 {
			parts = append(parts, breadcrumbActiveStyle.Render(seg))
		} else {
			parts = append(parts, breadcrumbInactiveStyle.Render(seg))
		}
	}
	return " " + strings.Join(parts, sep)
}

// renderFooter renders a full-width footer bar with keybinding hints.
func renderFooter(bindings string, width int) string {
	content := " " + bindings
	style := footerStyle.Width(width)
	return style.Render(content)
}

// renderLayout composes breadcrumb + body + footer into a full-screen layout.
func renderLayout(breadcrumb, body, footer string, width, height int) string {
	if width == 0 || height == 0 {
		return body
	}

	var b strings.Builder

	// Breadcrumb bar (1 line).
	bc := breadcrumb
	if bc != "" {
		b.WriteString(bc)
		b.WriteString("\n")
	}

	// Body fills the remaining space.
	b.WriteString(body)

	// Pad to push footer to bottom.
	rendered := b.String()
	lines := strings.Count(rendered, "\n") + 1

	footerLines := 1
	if footer != "" {
		footerLines = strings.Count(footer, "\n") + 1
	}

	targetLines := height - footerLines
	if lines < targetLines {
		rendered += strings.Repeat("\n", targetLines-lines)
	}

	if footer != "" {
		rendered += "\n" + footer
	}

	return rendered
}

// featureLabel returns the display name for a feature key.
func featureLabel(key string) string {
	switch key {
	case "ec2":
		return "EC2 Instances"
	case "subnets":
		return "Subnets"
	case "paramstore":
		return "Param Store"
	case "secretsmanager":
		return "Secrets Manager"
	case "ebsstorage":
		return "EBS Storage"
	case "iamroles":
		return "IAM Roles"
	case "s3":
		return "S3 Buckets"
	case "kms":
		return "KMS Keys"
	default:
		return key
	}
}

// regionsLabel returns a compact label for the selected regions.
func regionsLabel(regions []string) string {
	switch len(regions) {
	case 0:
		return ""
	case 1:
		return regions[0]
	case 2:
		return regions[0] + ", " + regions[1]
	default:
		return regions[0] + " +" + lipgloss.NewStyle().Foreground(catOverlay1).Render(
			fmt.Sprintf("%d more", len(regions)-1))
	}
}
