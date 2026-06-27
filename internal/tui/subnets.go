package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// SubnetsModel presents a hierarchical, scrollable view of Region -> VPC -> Subnets.
type SubnetsModel struct {
	data     []awsClient.RegionSubnetInfo
	viewport viewport.Model
	ready    bool // true once first WindowSizeMsg has been received
	width    int
	height   int
}

// Subnet table column widths.
const (
	subColName    = 20
	subColID      = 26
	subColCIDR    = 18
	subColAZ      = 16
	subColAvail   = 11
	subColDefault = 9
)

// NewSubnetsModel creates a SubnetsModel from the fetched region/VPC/subnet
// data.
func NewSubnetsModel(data []awsClient.RegionSubnetInfo) SubnetsModel {
	return SubnetsModel{
		data: data,
	}
}

// SetSize updates the terminal dimensions available for rendering.
func (m *SubnetsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	if w > 0 && h > 0 {
		m.viewport = viewport.New(w, max(h-4, 1))
		m.viewport.SetContent(m.renderContent())
		m.ready = true
	}
}

// Init satisfies tea.Model.
func (m SubnetsModel) Init() tea.Cmd {
	return nil
}

// Update handles key events and viewport updates.
func (m SubnetsModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

		if !m.ready {
			m.viewport = viewport.New(msg.Width, msg.Height-4)
			m.viewport.SetContent(m.renderContent())
			m.ready = true
			return m, nil
		}

		m.viewport.Width = msg.Width
		m.viewport.Height = msg.Height - 4
		m.viewport.SetContent(m.renderContent())
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q":
			return m, tea.Quit
		case "esc":
			return m, func() tea.Msg { return GoBackMsg{} }
		}
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// View renders the title, scrollable viewport, and status bar.
func (m SubnetsModel) View() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" VPC Subnets"))
	b.WriteString("\n")

	if !m.ready {
		b.WriteString(helpStyle.Render("  Initializing..."))
		return b.String()
	}

	b.WriteString(m.viewport.View())
	b.WriteString("\n")

	// Status bar with counts.
	regionCount, vpcCount, subnetCount := m.counts()
	stats := fmt.Sprintf("  %d region(s) | %d VPC(s) | %d subnet(s)",
		regionCount, vpcCount, subnetCount,
	)
	b.WriteString(statusBarStyle.Render(stats))

	return b.String()
}

// counts returns total regions, VPCs, and subnets in the data.
func (m *SubnetsModel) counts() (int, int, int) {
	regions := len(m.data)
	vpcs := 0
	subnets := 0
	for _, r := range m.data {
		vpcs += len(r.VPCInfos)
		for _, v := range r.VPCInfos {
			subnets += len(v.Subnets)
		}
	}
	return regions, vpcs, subnets
}

// renderContent builds the full string content for the viewport, showing
// Region -> VPC -> Subnet hierarchy with box-drawn tables.
func (m *SubnetsModel) renderContent() string {
	if len(m.data) == 0 {
		return helpStyle.Render("  No VPCs found in selected regions.")
	}

	var b strings.Builder

	for ri, region := range m.data {
		if ri > 0 {
			b.WriteString("\n")
		}

		// Region header.
		regionHeaderStyle := lipgloss.NewStyle().Foreground(catMauve).Bold(true)
		header := fmt.Sprintf(" Region: %s ", region.Region)
		padLen := max(2, m.width-len(header)-2)
		leftPad := padLen / 2
		rightPad := padLen - leftPad

		sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
		regionLine := sepStyle.Render(strings.Repeat("═", leftPad)) + regionHeaderStyle.Render(header) + sepStyle.Render(strings.Repeat("═", rightPad))
		b.WriteString(regionLine)
		b.WriteString("\n")

		if region.Error != nil {
			b.WriteString(errorStyle.Render(fmt.Sprintf("  Error: %v", region.Error)))
			b.WriteString("\n")
			continue
		}

		if len(region.VPCInfos) == 0 {
			b.WriteString(helpStyle.Render("  No VPCs in this region."))
			b.WriteString("\n")
			continue
		}

		for _, vpc := range region.VPCInfos {
			b.WriteString("\n")
			b.WriteString(activeItemStyle.Render(fmt.Sprintf("  VPC: %s", vpc.VPCId)))
			b.WriteString("\n")

			if vpc.Error != nil {
				errMsg := fmt.Sprintf("  Error fetching subnets for VPC %s: %v", vpc.VPCId, vpc.Error)
				b.WriteString(errorStyle.Render(errMsg))
				b.WriteString("\n")
				continue
			}

			if len(vpc.Subnets) == 0 {
				b.WriteString(helpStyle.Render("  No subnets in this VPC."))
				b.WriteString("\n")
				continue
			}

			b.WriteString(m.renderSubnetTable(vpc.Subnets))
		}
	}

	return b.String()
}

// renderSubnetTable builds a box-drawn table for the given subnets.
func (m *SubnetsModel) renderSubnetTable(subnets []awsClient.SubnetInfo) string {
	var b strings.Builder

	// Column widths with 1-char padding on each side inside the cell.
	widths := []int{subColName, subColID, subColCIDR, subColAZ, subColAvail, subColDefault}
	headers := []string{"Name", "Subnet ID", "CIDR", "AZ", "Avail IPs", "Default"}

	// Top border.
	b.WriteString("  ")
	b.WriteString(m.drawHorizontalBorder("┌", "┬", "┐", widths))
	b.WriteString("\n")

	// Header row.
	b.WriteString("  ")
	b.WriteString(m.drawRow(headers, widths))
	b.WriteString("\n")

	// Header separator.
	b.WriteString("  ")
	b.WriteString(m.drawHorizontalBorder("├", "┼", "┤", widths))
	b.WriteString("\n")

	// Data rows.
	for _, s := range subnets {
		defaultStr := "false"
		if s.DefaultForAZ {
			defaultStr = "true"
		}

		cells := []string{
			truncate(s.Name, subColName),
			truncate(s.SubnetID, subColID),
			truncate(s.CIDR, subColCIDR),
			truncate(s.AvailabilityZone, subColAZ),
			fmt.Sprintf("%d", s.AvailableIPs),
			defaultStr,
		}

		b.WriteString("  ")
		b.WriteString(m.drawRow(cells, widths))
		b.WriteString("\n")
	}

	// Bottom border.
	b.WriteString("  ")
	b.WriteString(m.drawHorizontalBorder("└", "┴", "┘", widths))
	b.WriteString("\n")

	return b.String()
}

// drawHorizontalBorder draws a horizontal border line for a box-drawn table.
func (m *SubnetsModel) drawHorizontalBorder(left, mid, right string, widths []int) string {
	borderStyle := lipgloss.NewStyle().Foreground(catSurface2)
	var parts []string
	for _, w := range widths {
		parts = append(parts, strings.Repeat("─", w+2)) // +2 for cell padding
	}
	return borderStyle.Render(left + strings.Join(parts, mid) + right)
}

// drawRow draws a single row of cells separated by vertical bars.
func (m *SubnetsModel) drawRow(cells []string, widths []int) string {
	borderStyle := lipgloss.NewStyle().Foreground(catSurface2)
	var parts []string
	for i, cell := range cells {
		w := widths[i]
		parts = append(parts, fmt.Sprintf(" %-*s ", w, cell))
	}
	return borderStyle.Render("│") + strings.Join(parts, borderStyle.Render("│")) + borderStyle.Render("│")
}
