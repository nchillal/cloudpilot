package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// S3 message types.
type (
	S3BucketsLoadedMsg struct {
		Buckets []awsClient.S3Bucket
		Errors  []error
	}
	S3BucketDetailsLoadedMsg struct {
		Details awsClient.S3BucketDetails
	}
	S3ObjectsLoadedMsg struct {
		Result awsClient.S3ListResult
		Append bool
	}
	RefreshS3Msg struct{}
)

// S3Controller owns the S3 bucket browsing flow with a 6-state machine.
type S3Controller struct {
	pool   *awsClient.ClientPool
	config *config.Config

	state   s3CtrlState
	spinner spinner.Model
	done    bool

	bucketList     S3BucketListModel
	selectedBucket awsClient.S3Bucket

	detailVP    viewport.Model
	detailReady bool
	details     awsClient.S3BucketDetails

	contentsModel S3ContentsModel

	width, height int
}

type s3CtrlState int

const (
	s3CtrlLoading         s3CtrlState = iota
	s3CtrlBucketList
	s3CtrlLoadingDetails
	s3CtrlBucketDetails
	s3CtrlLoadingContents
	s3CtrlContents
)

func NewS3Controller(pool *awsClient.ClientPool, cfg *config.Config) *S3Controller {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &S3Controller{
		pool:    pool,
		config:  cfg,
		state:   s3CtrlLoading,
		spinner: s,
	}
}

func (c *S3Controller) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchBuckets())
}

func (c *S3Controller) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.bucketList.SetSize(msg.Width, msg.Height)
		c.contentsModel.SetSize(msg.Width, msg.Height)
		if c.detailReady {
			c.detailVP.Width = msg.Width
			c.detailVP.Height = max(msg.Height-6, 4)
		}
		return c, nil

	case S3BucketsLoadedMsg:
		c.state = s3CtrlBucketList
		c.bucketList = NewS3BucketListModel(msg.Buckets, msg.Errors)
		c.bucketList.SetSize(c.width, c.height)
		return c, nil

	case S3BucketSelectMsg:
		c.selectedBucket = msg.Bucket
		c.state = s3CtrlLoadingDetails
		c.detailReady = false
		return c, tea.Batch(c.spinner.Tick, c.fetchBucketDetails(msg.Bucket.Name, msg.Bucket.Region))

	case S3BucketDetailsLoadedMsg:
		c.details = msg.Details
		c.state = s3CtrlBucketDetails
		c.detailVP = viewport.New(c.width, max(c.height-6, 4))
		c.detailVP.SetContent(c.renderBucketDetails())
		c.detailReady = true
		return c, nil

	case S3ObjectsLoadedMsg:
		if msg.Result.Err != nil {
			// On error, stay in current state — show error in contents.
			return c, nil
		}
		if msg.Append {
			c.contentsModel.AppendResults(msg.Result)
			return c, nil
		}
		c.contentsModel = NewS3ContentsModel(
			c.selectedBucket.Name,
			c.selectedBucket.Region,
			msg.Result.Prefix,
			msg.Result,
		)
		c.contentsModel.SetSize(c.width, c.height)
		c.state = s3CtrlContents
		return c, nil

	case S3NavigateIntoMsg:
		c.state = s3CtrlLoadingContents
		c.contentsModel.NavigateInto(msg.Prefix)
		return c, tea.Batch(c.spinner.Tick, c.fetchContents(
			c.selectedBucket.Name,
			c.selectedBucket.Region,
			msg.Prefix,
			nil,
		))

	case S3NavigateUpMsg:
		newPrefix := c.contentsModel.NavigateUp()
		c.state = s3CtrlLoadingContents
		return c, tea.Batch(c.spinner.Tick, c.fetchContents(
			c.selectedBucket.Name,
			c.selectedBucket.Region,
			newPrefix,
			nil,
		))

	case S3LoadMoreMsg:
		token := c.contentsModel.continuationToken
		if token != nil {
			return c, c.fetchContentsAppend(
				c.selectedBucket.Name,
				c.selectedBucket.Region,
				c.contentsModel.currentPrefix,
				token,
			)
		}
		return c, nil

	case RefreshS3Msg:
		c.state = s3CtrlLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchBuckets())

	case GoBackMsg:
		switch c.state {
		case s3CtrlContents:
			c.state = s3CtrlBucketDetails
			return c, nil
		case s3CtrlBucketDetails:
			c.state = s3CtrlBucketList
			return c, nil
		case s3CtrlBucketList:
			c.done = true
			return c, nil
		default:
			c.done = true
			return c, nil
		}

	case spinner.TickMsg:
		switch c.state {
		case s3CtrlLoading, s3CtrlLoadingDetails, s3CtrlLoadingContents:
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	// Forward messages to the active sub-model.
	switch c.state {
	case s3CtrlBucketList:
		_, cmd := c.bucketList.Update(msg)
		return c, cmd
	case s3CtrlBucketDetails:
		if c.detailReady {
			if keyMsg, ok := msg.(tea.KeyMsg); ok {
				switch keyMsg.String() {
				case "enter", "b":
					c.state = s3CtrlLoadingContents
					return c, tea.Batch(c.spinner.Tick, c.fetchContents(
						c.selectedBucket.Name,
						c.selectedBucket.Region,
						"",
						nil,
					))
				case "esc":
					return c, func() tea.Msg { return GoBackMsg{} }
				case "q":
					return c, tea.Quit
				}
			}
			var cmd tea.Cmd
			c.detailVP, cmd = c.detailVP.Update(msg)
			return c, cmd
		}
	case s3CtrlContents:
		var cmd tea.Cmd
		c.contentsModel, cmd = c.contentsModel.Update(msg)
		return c, cmd
	}

	return c, nil
}

func (c *S3Controller) View() string {
	switch c.state {
	case s3CtrlLoading:
		return "\n  " + c.spinner.View() + " Fetching S3 buckets...\n"
	case s3CtrlBucketList:
		return c.bucketList.View()
	case s3CtrlLoadingDetails:
		return "\n  " + c.spinner.View() + " Fetching bucket details...\n"
	case s3CtrlBucketDetails:
		return c.renderBucketDetailsView()
	case s3CtrlLoadingContents:
		return "\n  " + c.spinner.View() + " Fetching bucket contents...\n"
	case s3CtrlContents:
		return c.contentsModel.View()
	}
	return ""
}

func (c *S3Controller) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.bucketList.SetSize(w, h)
	c.contentsModel.SetSize(w, h)
	if c.detailReady {
		c.detailVP.Width = w
		c.detailVP.Height = max(h-6, 4)
	}
}

func (c *S3Controller) Done() bool { return c.done }
func (c *S3Controller) Result() any { return nil }

func (c *S3Controller) HelpKeys() string {
	switch c.state {
	case s3CtrlLoading, s3CtrlLoadingDetails, s3CtrlLoadingContents:
		return "ctrl+c quit"
	case s3CtrlBucketList:
		return "enter select | s sort | / search | r refresh | esc back | q quit"
	case s3CtrlBucketDetails:
		return "enter browse contents | b browse contents | esc back | q quit"
	case s3CtrlContents:
		return c.contentsModel.helpKeys()
	}
	return ""
}

// renderBucketDetailsView wraps the detail viewport with a title and footer.
func (c *S3Controller) renderBucketDetailsView() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" S3 Bucket -- " + c.details.Name))
	b.WriteString("\n")

	sepLen := c.width - 4
	if sepLen < 20 {
		sepLen = 20
	}
	sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
	b.WriteString(sepStyle.Render("  " + strings.Repeat("-", sepLen)))
	b.WriteString("\n")

	if c.detailReady {
		b.WriteString(c.detailVP.View())
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render("  [enter] Browse contents | [esc] Back"))

	return b.String()
}

// renderBucketDetails builds the content string for the detail viewport.
func (c *S3Controller) renderBucketDetails() string {
	d := c.details
	var b strings.Builder

	writeField := func(label, value string) {
		b.WriteString(fmt.Sprintf("  %-18s %s\n", label, value))
	}

	writeField("Region:", d.Region)

	created := "-"
	if !d.CreationDate.IsZero() {
		created = d.CreationDate.Format("2006-01-02 15:04")
	}
	writeField("Created:", created)
	writeField("Versioning:", d.VersioningStatus)
	writeField("Encryption:", d.EncryptionConfig)

	b.WriteString("\n")
	b.WriteString("  Public Access Block:\n")
	if d.PublicAccessBlock != "" {
		b.WriteString("    " + d.PublicAccessBlock + "\n")
	} else {
		b.WriteString("    Not configured\n")
	}

	b.WriteString("\n")
	if d.PolicyExists {
		writeField("Bucket Policy:", "Exists")
	} else {
		writeField("Bucket Policy:", "Does not exist")
	}

	b.WriteString("\n")
	b.WriteString("  Lifecycle Rules:\n")
	if len(d.LifecycleRules) == 0 {
		b.WriteString("    None\n")
	} else {
		for i, rule := range d.LifecycleRules {
			b.WriteString(fmt.Sprintf("    %d. %s\n", i+1, rule))
		}
	}

	b.WriteString("\n")
	b.WriteString("  Tags:\n")
	if len(d.Tags) == 0 {
		b.WriteString("    None\n")
	} else {
		keys := make([]string, 0, len(d.Tags))
		for k := range d.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("    %s = %s\n", k, d.Tags[k]))
		}
	}

	if len(d.Errors) > 0 {
		b.WriteString("\n")
		b.WriteString(warningStyle.Render("  Warnings:") + "\n")
		for _, e := range d.Errors {
			b.WriteString(warningStyle.Render("    - "+e) + "\n")
		}
	}

	return b.String()
}

// ── Fetch commands ────────────────────────────────────────────────────────────

func (c *S3Controller) fetchBuckets() tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		if pool == nil {
			return S3BucketsLoadedMsg{Errors: []error{errors.New("AWS client not initialized")}}
		}
		ctx := context.Background()
		buckets, errs := awsClient.FetchBuckets(ctx, pool)
		return S3BucketsLoadedMsg{Buckets: buckets, Errors: errs}
	}
}

func (c *S3Controller) fetchBucketDetails(name, region string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		details := awsClient.FetchBucketDetails(ctx, pool, name, region)
		return S3BucketDetailsLoadedMsg{Details: details}
	}
}

func (c *S3Controller) fetchContents(bucket, region, prefix string, token *string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		result := awsClient.ListBucketObjects(ctx, pool, bucket, region, prefix, token)
		return S3ObjectsLoadedMsg{Result: result, Append: false}
	}
}

func (c *S3Controller) fetchContentsAppend(bucket, region, prefix string, token *string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		result := awsClient.ListBucketObjects(ctx, pool, bucket, region, prefix, token)
		return S3ObjectsLoadedMsg{Result: result, Append: true}
	}
}
