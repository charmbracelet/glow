// Package main provides the entry point for the Glow CLI application.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"mvdan.cc/sh/v3/shell"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/glow/v3/media"
	gpager "charm.land/glow/v3/pager"
	"charm.land/glow/v3/ui"
	"charm.land/glow/v3/utils"
	"github.com/caarlos0/env/v11"
	"github.com/charmbracelet/log"
	gap "github.com/muesli/go-app-paths"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var (
	// Version as provided by goreleaser.
	Version = ""
	// CommitSHA as provided by goreleaser.
	CommitSHA = ""

	readmeNames      = []string{"README.md", "README", "Readme.md", "Readme", "readme.md", "readme"}
	configFile       string
	pager            bool
	tui              bool
	style            string
	width            uint
	showAllFiles     bool
	showLineNumbers  bool
	preserveNewLines bool
	mouse            bool
	images           bool
	imageMaxRows     int
	loadRemoteImages bool
	enableMermaid    bool

	// imageProtocol is the graphics protocol detected for the terminal. It
	// is resolved at most once via imageProtocolForCLI.
	imageProtocol ansi.ImageProtocol
	detectOnce    sync.Once

	rootCmd = &cobra.Command{
		Use:   "glow [SOURCE|DIR]",
		Short: "Render markdown on the CLI, with pizzazz!",
		Long: paragraph(
			fmt.Sprintf("\nRender markdown on the CLI, %s!", keyword("with pizzazz")),
		),
		SilenceErrors:    false,
		SilenceUsage:     true,
		TraverseChildren: true,
		Args:             cobra.MaximumNArgs(1),
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return nil, cobra.ShellCompDirectiveDefault
		},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return validateOptions(cmd)
		},
		RunE: execute,
	}
)

// source provides a readable markdown source.
type source struct {
	reader io.ReadCloser
	URL    string
}

// sourceFromArg parses an argument and creates a readable source for it.
func sourceFromArg(arg string) (*source, error) {
	// from stdin
	if arg == "-" {
		return &source{reader: os.Stdin}, nil
	}

	// a GitHub or GitLab URL (even without the protocol):
	src, err := readmeURL(arg)
	if src != nil && err == nil {
		// if there's an error, try next methods...
		return src, nil
	}

	// HTTP(S) URLs:
	if u, err := url.ParseRequestURI(arg); err == nil && strings.Contains(arg, "://") { //nolint:nestif
		if u.Scheme != "" {
			if u.Scheme != "http" && u.Scheme != "https" {
				return nil, fmt.Errorf("%s is not a supported protocol", u.Scheme)
			}
			// consumer of the source is responsible for closing the ReadCloser.
			resp, err := http.Get(u.String()) //nolint: noctx,bodyclose
			if err != nil {
				return nil, fmt.Errorf("unable to get url: %w", err)
			}
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("HTTP status %d", resp.StatusCode)
			}
			return &source{resp.Body, u.String()}, nil
		}
	}

	// a directory:
	if len(arg) == 0 {
		// use the current working dir if no argument was supplied
		arg = "."
	}
	st, err := os.Stat(arg)
	if err == nil && st.IsDir() { //nolint:nestif
		var src *source
		_ = filepath.Walk(arg, func(path string, _ os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			for _, v := range readmeNames {
				if strings.EqualFold(filepath.Base(path), v) {
					r, err := os.Open(path)
					if err != nil {
						continue
					}

					u, _ := filepath.Abs(path)
					src = &source{r, u}

					// abort filepath.Walk
					return errors.New("source found")
				}
			}
			return nil
		})

		if src != nil {
			return src, nil
		}

		return nil, errors.New("missing markdown source")
	}

	r, err := os.Open(arg)
	if err != nil {
		return nil, fmt.Errorf("unable to open file: %w", err)
	}
	u, err := filepath.Abs(arg)
	if err != nil {
		return nil, fmt.Errorf("unable to get absolute path: %w", err)
	}
	return &source{r, u}, nil
}

// validateStyle checks if the style is a default style, if not, checks that
// the custom style exists.
func validateStyle(style string) error {
	if style != "auto" && styles.DefaultStyles[style] == nil {
		style = utils.ExpandPath(style)
		if _, err := os.Stat(style); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("specified style does not exist: %s", style)
		} else if err != nil {
			return fmt.Errorf("unable to stat file: %w", err)
		}
	}
	return nil
}

func validateOptions(cmd *cobra.Command) error {
	// grab config values from Viper
	width = viper.GetUint("width")
	mouse = viper.GetBool("mouse")
	pager = viper.GetBool("pager")
	tui = viper.GetBool("tui")
	showAllFiles = viper.GetBool("all")
	preserveNewLines = viper.GetBool("preserveNewLines")
	showLineNumbers = viper.GetBool("showLineNumbers")
	images = viper.GetBool("images")
	imageMaxRows = viper.GetInt("imageMaxRows")
	loadRemoteImages = viper.GetBool("loadRemoteImages")
	enableMermaid = viper.GetBool("mermaid")

	if pager && tui {
		return errors.New("cannot use both pager and tui")
	}

	// validate the glamour style
	style = viper.GetString("style")
	if err := validateStyle(style); err != nil {
		return err
	}

	isTerminal := term.IsTerminal(int(os.Stdout.Fd()))
	// We want to use a special no-TTY style, when stdout is not a terminal
	// and there was no specific style passed by arg
	if !isTerminal && !cmd.Flags().Changed("style") {
		style = "notty"
	}

	// Detect terminal width
	if !cmd.Flags().Changed("width") { //nolint:nestif
		if isTerminal && width == 0 {
			w, _, err := term.GetSize(int(os.Stdout.Fd()))
			if err == nil {
				width = uint(w) //nolint:gosec
			}

			if width > 120 {
				width = 120
			}
		}
		if width == 0 {
			width = 80
		}
	}
	return nil
}

func stdinIsPipe() (bool, error) {
	stat, err := os.Stdin.Stat()
	if err != nil {
		return false, fmt.Errorf("unable to open file: %w", err)
	}
	if stat.Mode()&os.ModeCharDevice == 0 || stat.Size() > 0 {
		return true, nil
	}
	return false, nil
}

func execute(cmd *cobra.Command, args []string) error {
	// if stdin is a pipe then use stdin for input. note that you can also
	// explicitly use a - to read from stdin.
	if yes, err := stdinIsPipe(); err != nil {
		return err
	} else if yes {
		src := &source{reader: os.Stdin}
		defer src.reader.Close() //nolint:errcheck
		return executeCLI(cmd, src, os.Stdout)
	}

	switch len(args) {
	// TUI running on cwd
	case 0:
		return runTUI("", "")

	// TUI with possible dir argument
	case 1:
		// Validate that the argument is a directory. If it's not treat it as
		// an argument to the non-TUI version of Glow (via fallthrough).
		info, err := os.Stat(args[0])
		if err == nil && info.IsDir() {
			p, err := filepath.Abs(args[0])
			if err == nil {
				return runTUI(p, "")
			}
		}
		fallthrough

	// CLI
	default:
		for _, arg := range args {
			if err := executeArg(cmd, arg, os.Stdout); err != nil {
				return err
			}
		}
	}

	return nil
}

func executeArg(cmd *cobra.Command, arg string, w io.Writer) error {
	// create an io.Reader from the markdown source in cli-args
	src, err := sourceFromArg(arg)
	if err != nil {
		return err
	}
	defer src.reader.Close() //nolint:errcheck
	return executeCLI(cmd, src, w)
}

func executeCLI(cmd *cobra.Command, src *source, w io.Writer) error {
	b, err := io.ReadAll(src.reader)
	if err != nil {
		return fmt.Errorf("unable to read from reader: %w", err)
	}

	b = utils.RemoveFrontmatter(b)

	// render
	var baseURL string
	if isURL(src.URL) {
		if u, err := url.ParseRequestURI(src.URL); err == nil {
			u.Path = filepath.Dir(u.Path)
			baseURL = u.String() + "/"
		}
	} else {
		// Resolve image URLs relative to the document's directory. This
		// uses a file:// URL so that relative references also resolve on
		// platforms where absolute paths are no valid URL paths, like
		// Windows.
		baseURL = utils.FileBaseURL(src.URL)
	}

	isCode := !utils.IsMarkdownFile(src.URL)
	isPager := pager
	isTUI := tui

	rawContent := string(b)
	if isTUI {
		path := ""
		if !isURL(src.URL) {
			path = src.URL
		}
		return runTUI(path, rawContent)
	}

	// Direct CLI output uses Glamour's native image rendering. Pager mode (-p)
	// uses Glow's graphics-aware pager (with viewport-clipped Sixel/Kitty/iTerm2
	// or half-block fallback for external pagers), while Mermaid diagrams are
	// rendered in all non-code modes.
	useGlamourImages := images && !isCode && !isPager

	// initialize glamour
	options := []glamour.TermRendererOption{
		utils.GlamourStyle(style, isCode),
		glamour.WithWordWrap(int(width)), //nolint:gosec
		glamour.WithBaseURL(baseURL),
		glamour.WithPreservedNewLines(),
	}
	if utils.SupportsHyperlinks(os.Environ()) {
		options = append(options, glamour.WithHyperlinkMode(ansi.HyperlinkModeInline))
	}
	if useGlamourImages {
		if p := imageProtocolForCLI(); p != ansi.ImageProtocolNone {
			options = append(options,
				glamour.WithImageProtocol(p),
				glamour.WithMaxImageSize(0, imageMaxRows),
			)
			if loadRemoteImages {
				options = append(options, glamour.WithRemoteImages())
			} else {
				options = append(options, glamour.WithRemoteImageNotLoadedNote(ui.RemoteImageNotLoadedNote))
			}
		}
	}
	r, err := glamour.NewTermRenderer(options...)
	if err != nil {
		return fmt.Errorf("unable to create renderer: %w", err)
	}

	content := rawContent
	ext := filepath.Ext(src.URL)
	if isCode {
		content = utils.WrapCodeBlock(rawContent, ext)
	}

	var mediaPre media.PreprocessResult
	isTTY := term.IsTerminal(int(os.Stdout.Fd()))
	pagerImages := isPager && images && !isCode
	if !isCode && (enableMermaid || pagerImages) {
		mediaPre = preprocessCLIMedia(cmd, content, src.URL, baseURL, isPager, pagerImages, isTTY)
		content = mediaPre.Markdown
	}

	out, err := r.Render(content)
	if err != nil {
		return fmt.Errorf("unable to render markdown: %w", err)
	}

	out = utils.ApplyTextSizing(out)
	out, placements := media.SpliceWithPlacements(out, mediaPre)

	// display
	switch {
	case isPager:
		if len(placements) > 0 {
			title := filepath.Base(src.URL)
			if title == "" || title == "." {
				title = "stdin"
			}
			if err := gpager.Run(gpager.Options{
				Title:      title,
				Content:    out,
				Placements: placements,
				Style:      style,
				Protocol:   mediaPre.Protocol,
			}); err == nil {
				return nil
			}
		}

		pagerCmd := os.Getenv("PAGER")
		if pagerCmd == "" {
			pagerCmd = "less -r"
		}

		fields, err := shell.Fields(pagerCmd, os.Getenv)
		if err != nil || len(fields) == 0 {
			return fmt.Errorf("unable to parse PAGER command: %s", pagerCmd)
		}
		c := exec.Command(fields[0], fields[1:]...) //nolint:gosec
		c.Stdin = strings.NewReader(out)
		c.Stdout = os.Stdout
		if err := c.Run(); err != nil {
			return fmt.Errorf("unable to run command: %w", err)
		}
		return nil
	default:
		if _, err = fmt.Fprint(w, out); err != nil {
			return fmt.Errorf("unable to write to writer: %w", err)
		}
		return nil
	}
}

func preprocessCLIMedia(cmd *cobra.Command, content, srcURL, baseURL string, isPager, pagerImages, isTTY bool) media.PreprocessResult {
	mediaWidth := int(width)
	if mediaWidth == 0 {
		mediaWidth = 80
	}
	if !cmd.Flags().Changed("width") && isTTY {
		mediaWidth = adaptMediaWidth(mediaWidth)
	}

	baseDir := ""
	if srcURL != "" && !isURL(srcURL) {
		baseDir = filepath.Dir(srcURL)
	} else if cwd, err := os.Getwd(); err == nil {
		baseDir = cwd
	}

	proto, err := media.ParseImageProtocol(os.Getenv("GLOW_IMAGE_PROTOCOL"))
	if err != nil {
		proto = media.ProtocolAuto
	}
	useBuiltinPager := pagerImages && canUseBuiltinGraphicsPager(isTTY, proto)

	var cellW, cellH int
	maxImgRows := imageMaxRows
	if useBuiltinPager {
		caps := media.ProbeTerminal()
		cellW, cellH = caps.CellW, caps.CellH
		if maxImgRows <= 0 && caps.Rows > 0 {
			maxImgRows = min(max(caps.Rows-6, 18), 42)
		}
	}

	return media.Preprocess(content, media.RenderOptions{
		BaseDir:          baseDir,
		BaseURL:          baseURL,
		MaxWidth:         mediaWidth,
		MaxImageRows:     maxImgRows,
		Style:            style,
		ImageProtocol:    proto,
		EnableMermaid:    enableMermaid,
		EnableImages:     pagerImages,
		LoadRemoteImages: loadRemoteImages,
		PagerMode:        isPager,
		BuiltinPagerMode: useBuiltinPager,
		IsTTY:            isTTY,
		CellW:            cellW,
		CellH:            cellH,
	})
}

func adaptMediaWidth(current int) int {
	termW, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || termW <= 0 {
		return current
	}
	if termW-2 < current {
		return max(36, termW-2)
	}
	if termW-2 > current {
		return min(termW-2, 140)
	}
	return current
}

// canUseBuiltinGraphicsPager reports whether glow -p should use its built-in
// graphics-aware pager (which renders viewport-clipped Sixel/Kitty/iTerm2
// images at native pixel resolution). It activates automatically when PAGER is
// unset or standard "less", while honoring custom pagers or GLOW_BUILTIN_PAGER=0.
func canUseBuiltinGraphicsPager(isTTY bool, proto media.ImageProtocol) bool {
	if !isTTY {
		return false
	}
	if proto == media.ProtocolHalfBlock || proto == media.ProtocolASCII || proto == media.ProtocolNone {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GLOW_BUILTIN_PAGER"))) {
	case "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	}
	if media.IsNativeGraphicsProtocol(proto) {
		return true
	}
	pagerEnv := strings.TrimSpace(os.Getenv("PAGER"))
	if pagerEnv == "" {
		return true
	}
	fields, err := shell.Fields(pagerEnv, os.Getenv)
	if err != nil || len(fields) == 0 {
		return true
	}
	base := strings.ToLower(filepath.Base(fields[0]))
	return base == "less"
}

func runTUI(path string, content string) error {
	// detect text sizing support before bubbletea takes over the terminal
	_ = utils.TextSizingEnabled()

	// Read environment to get debugging stuff
	cfg, err := env.ParseAs[ui.Config]()
	if err != nil {
		return fmt.Errorf("error parsing config: %v", err)
	}

	// use style set in env, or auto if unset
	if err := validateStyle(cfg.GlamourStyle); err != nil {
		cfg.GlamourStyle = style
	}

	cfg.Path = path
	cfg.ShowAllFiles = showAllFiles
	cfg.ShowLineNumbers = showLineNumbers
	cfg.GlamourMaxWidth = width
	cfg.EnableMouse = mouse
	cfg.PreserveNewLines = preserveNewLines
	cfg.Images = viper.GetBool("images")
	cfg.ImageMaxRows = viper.GetInt("imageMaxRows")
	// The env var is read by env.ParseAs, the config file by Viper.
	cfg.LoadRemoteImages = cfg.LoadRemoteImages || viper.GetBool("loadRemoteImages")
	cfg.DisableMermaid = cfg.DisableMermaid || !enableMermaid

	// Run Bubble Tea program
	prog, cleanup := ui.NewProgram(cfg, content)
	defer cleanup()
	if _, err := prog.Run(); err != nil {
		return fmt.Errorf("unable to run tui program: %w", err)
	}

	return nil
}

// imageProtocolForCLI detects the terminal's graphics protocol at most once
// per run, so rendering multiple sources doesn't query the terminal
// repeatedly.
func imageProtocolForCLI() ansi.ImageProtocol {
	detectOnce.Do(func() {
		imageProtocol = utils.DetectImageProtocol()
		if imageProtocol != ansi.ImageProtocolNone {
			log.Debug("terminal graphics protocol detected", "protocol", imageProtocol)
		}
	})
	return imageProtocol
}

func main() {
	closer, err := setupLog()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if err := rootCmd.Execute(); err != nil {
		_ = closer()
		os.Exit(1)
	}
	_ = closer()
}

func init() {
	tryLoadConfigFromDefaultPlaces()
	if len(CommitSHA) >= 7 {
		vt := rootCmd.VersionTemplate()
		rootCmd.SetVersionTemplate(vt[:len(vt)-1] + " (" + CommitSHA[0:7] + ")\n")
	}
	if Version == "" {
		Version = "unknown (built from source)"
	}
	rootCmd.Version = Version
	rootCmd.InitDefaultCompletionCmd()

	// "Glow Classic" cli arguments
	rootCmd.PersistentFlags().StringVar(&configFile, "config", "", fmt.Sprintf("config file (default %s)", viper.GetViper().ConfigFileUsed()))
	rootCmd.Flags().BoolVarP(&pager, "pager", "p", false, "display with pager")
	rootCmd.Flags().BoolVarP(&tui, "tui", "t", false, "display with tui")
	rootCmd.Flags().StringVarP(&style, "style", "s", "auto", "style name or JSON path")
	rootCmd.Flags().UintVarP(&width, "width", "w", 0, "word-wrap at width (set to 0 to disable)")
	rootCmd.Flags().BoolVarP(&showAllFiles, "all", "a", false, "show system files and directories (TUI-mode only)")
	rootCmd.Flags().BoolVarP(&showLineNumbers, "line-numbers", "l", false, "show line numbers (TUI-mode only)")
	rootCmd.Flags().BoolVarP(&preserveNewLines, "preserve-new-lines", "n", false, "preserve newlines in the output")
	rootCmd.Flags().BoolVarP(&images, "images", "", true, "render images when the terminal supports it (kitty or sixel graphics; GLOW_IMAGE_PROTOCOL to override)")
	rootCmd.Flags().IntVar(&imageMaxRows, "image-max-rows", 20, "maximum number of terminal rows an image may occupy (0 for no limit)")
	rootCmd.Flags().BoolVar(&enableMermaid, "mermaid", true, "render fenced mermaid diagrams")
	rootCmd.Flags().BoolVarP(&mouse, "mouse", "m", false, "enable mouse wheel (TUI-mode only)")
	_ = rootCmd.Flags().MarkHidden("mouse")

	// Config bindings
	_ = viper.BindPFlag("pager", rootCmd.Flags().Lookup("pager"))
	_ = viper.BindPFlag("tui", rootCmd.Flags().Lookup("tui"))
	_ = viper.BindPFlag("style", rootCmd.Flags().Lookup("style"))
	_ = viper.BindPFlag("width", rootCmd.Flags().Lookup("width"))
	_ = viper.BindPFlag("debug", rootCmd.Flags().Lookup("debug"))
	_ = viper.BindPFlag("mouse", rootCmd.Flags().Lookup("mouse"))
	_ = viper.BindPFlag("preserveNewLines", rootCmd.Flags().Lookup("preserve-new-lines"))
	_ = viper.BindPFlag("showLineNumbers", rootCmd.Flags().Lookup("line-numbers"))
	_ = viper.BindPFlag("all", rootCmd.Flags().Lookup("all"))
	_ = viper.BindPFlag("images", rootCmd.Flags().Lookup("images"))
	_ = viper.BindPFlag("imageMaxRows", rootCmd.Flags().Lookup("image-max-rows"))
	_ = viper.BindPFlag("mermaid", rootCmd.Flags().Lookup("mermaid"))

	viper.SetDefault("style", "auto")
	viper.SetDefault("width", 0)
	viper.SetDefault("all", true)
	viper.SetDefault("images", true)
	viper.SetDefault("imageMaxRows", 20)
	viper.SetDefault("loadRemoteImages", false)
	viper.SetDefault("mermaid", true)

	rootCmd.AddCommand(configCmd, manCmd)
}

func tryLoadConfigFromDefaultPlaces() {
	scope := gap.NewScope(gap.User, "glow")
	dirs, err := scope.ConfigDirs()
	if err != nil {
		fmt.Println("Could not load find configuration directory.")
		os.Exit(1)
	}

	if c := os.Getenv("XDG_CONFIG_HOME"); c != "" {
		dirs = append([]string{filepath.Join(c, "glow")}, dirs...)
	}

	if c := os.Getenv("GLOW_CONFIG_HOME"); c != "" {
		dirs = append([]string{c}, dirs...)
	}

	for _, v := range dirs {
		viper.AddConfigPath(v)
	}

	viper.SetConfigName("glow")
	viper.SetConfigType("yaml")
	viper.SetEnvPrefix("glow")
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			log.Warn("Could not parse configuration file", "err", err)
		}
	}

	if used := viper.ConfigFileUsed(); used != "" {
		log.Debug("Using configuration file", "path", viper.ConfigFileUsed())
		return
	}

	if viper.ConfigFileUsed() == "" {
		configFile = filepath.Join(dirs[0], "glow.yml")
	}
	if err := ensureConfigFile(); err != nil {
		log.Error("Could not create default configuration", "error", err)
	}
}
