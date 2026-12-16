package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"px/internal/daemon"
	"px/internal/ipc"
	"px/internal/logx"
	"px/internal/service"
	"px/internal/tui"
)

const version = "0.1.8"

const (
	colorMauve  = "\x1b[38;2;198;160;246m"
	colorBlue   = "\x1b[38;2;138;173;244m"
	colorGreen  = "\x1b[38;2;166;218;149m"
	colorYellow = "\x1b[38;2;238;212;159m"
	colorBold   = "\x1b[1m"
	colorReset  = "\x1b[0m"
)

// command is the shared data source for dispatch and help rendering.
type command struct {
	name    string
	summary string
	usage   string
	options [][2]string
	run     func(args []string) int
}

var examples = map[string][]string{
	"run":         {"px run", "px run --config /etc/px/config.json"},
	"install":     {"sudo px install", "sudo px install --config /etc/px/config.json"},
	"uninstall":   {"sudo px uninstall"},
	"connections": {"px connections", "px connections --json", "px connections -n 10 --direct"},
}

var configOption = [2]string{"--config <path>", "state file path, default ~/.config/px/config.json"}

var runCommand = command{
	name:    "run",
	summary: "Run the daemon in the foreground",
	usage:   "px run [--config <path>]",
	options: [][2]string{configOption},
	run: func(args []string) int {
		configPath, ok := parseConfigArg("run", args)
		if !ok {
			return 1
		}
		if !requireRoot() {
			return 1
		}
		if err := daemon.Run(configPath); err != nil {
			logx.Error("%v", err)
			return 1
		}
		return 0
	},
}

var installCommand = command{
	name:    "install",
	summary: "Install the systemd service",
	usage:   "px install [--config <path>]",
	options: [][2]string{configOption},
	run:     runInstall,
}

var uninstallCommand = command{
	name:    "uninstall",
	summary: "Remove the systemd service",
	usage:   "px uninstall",
	run:     runUninstall,
}

var connectionsOptions = [][2]string{
	{"-n <count>", "print at most count connections"},
	{"--json", "print one JSON array instead of the table"},
	{"--direct", "show only the connections the kernel carries directly"},
	{"--proxy", "show only the connections a proxy carries"},
}

var connectionsCommand = command{
	name:    "connections",
	summary: "List the live connections of the daemon",
	usage:   "px connections [-n <count>] [--json] [--direct|--proxy]",
	options: connectionsOptions,
	run:     runConnections,
}

// commands is the ordered command list the overview page and the dispatcher
// walk. init fills it because the command bodies print their own help page.
var commands []command

func init() {
	commands = []command{runCommand, installCommand, uninstallCommand, connectionsCommand}
}

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

// dispatch resolves one command line and returns the process exit code.
func dispatch(args []string) int {
	if len(args) == 0 {
		return runTUI()
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage()
		return 0
	case "-v", "-V", "--version":
		fmt.Printf("%spx%s %s%s%s\n", colorBlue, colorReset, colorGreen, version, colorReset)
		return 0
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		if hasHelpFlag(args[1:]) {
			printCommandUsage(c)
			return 0
		}
		return c.run(args[1:])
	}
	logx.Error("unknown command %q", args[0])
	printUsage()
	return 1
}

// parseConfigArg reads the config path of one command and prints the command
// page when the arguments do not parse.
func parseConfigArg(name string, args []string) (string, bool) {
	path, err := parseConfigPath(args)
	if err != nil {
		logx.Error("%v", err)
		printCommandUsageOf(name)
		return "", false
	}
	return path, true
}

// printCommandUsageOf prints the command page of one command name.
func printCommandUsageOf(name string) {
	for _, c := range commands {
		if c.name == name {
			printCommandUsage(c)
			return
		}
	}
}

// parseConfigPath reads the optional --config flag and rejects anything else.
func parseConfigPath(args []string) (string, error) {
	path := defaultConfigPath()
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--config":
			if i+1 >= len(args) {
				return "", fmt.Errorf("--config needs a path")
			}
			i++
			path = args[i]
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimPrefix(arg, "--config=")
		default:
			return "", fmt.Errorf("unexpected argument %q", arg)
		}
	}
	return path, nil
}

func hasHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func defaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(dir, "px", "config.json")
}

// requireRoot reports an error and returns false unless the process runs
// as root, so privileged commands fail before any work starts.
func requireRoot() bool {
	if os.Geteuid() != 0 {
		logx.Error("root is required, run with sudo")
		return false
	}
	return true
}

func runTUI() int {
	tui.SetVersion(version)
	if err := tui.Run(); err != nil {
		logx.Error("%v", err)
		logx.Info("start the daemon first: systemctl start px")
		return 1
	}
	return 0
}

func runInstall(args []string) int {
	configPath, ok := parseConfigArg("install", args)
	if !ok {
		return 1
	}
	if !requireRoot() {
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	configPath, err = filepath.Abs(configPath)
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	logx.Info("installing systemd service")
	if err := service.Install(exe, configPath); err != nil {
		logx.Error("%v", err)
		return 1
	}
	logx.Success("service installed, config at %s", configPath)
	return 0
}

func runUninstall(args []string) int {
	if !requireRoot() {
		return 1
	}
	logx.Info("removing systemd service")
	if err := service.Uninstall(); err != nil {
		logx.Error("%v", err)
		return 1
	}
	logx.Success("service removed")
	return 0
}

// connectionColumns are the table headers of the connection list in print order.
var connectionColumns = []string{"NETWORK", "HOST", "CHAIN", "RULE", "UP", "DOWN"}

// chainColumn is the index of the chain column, the one cell wearing a color.
const chainColumn = 2

// cellWidth measures text the way the terminal draws it, the same condition
// the TUI measures with.
var cellWidth = runewidth.Condition{EastAsianWidth: false, StrictEmojiNeutral: true}

// connectionRow is one printable line of the connection table.
type connectionRow struct {
	cells  []string
	direct bool
}

// connectionsFlags is what the connection list flags ask for. A limit of 0
// keeps every connection.
type connectionsFlags struct {
	limit  int
	json   bool
	direct bool
	proxy  bool
}

func runConnections(args []string) int {
	flags, err := parseConnectionsFlags(args)
	if err != nil {
		logx.Error("%v", err)
		printCommandUsageOf("connections")
		return 1
	}
	resp, err := ipc.Command(ipc.Request{Command: ipc.CmdConnections})
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	if !resp.OK {
		logx.Error("%s", resp.Error)
		return 1
	}
	var info ipc.ConnectionsInfo
	if err := json.Unmarshal(resp.Data, &info); err != nil {
		logx.Error("%v", err)
		return 1
	}
	filtered := filterConnections(info.Connections, flags)
	if flags.json {
		return printConnectionsJSON(limitConnections(filtered, flags.limit))
	}
	if len(info.Connections) == 0 {
		logx.Warn("no live connection")
		return 0
	}
	if len(filtered) == 0 {
		logx.Warn("no connection matches the filter")
		return 0
	}
	shown := limitConnections(filtered, flags.limit)
	rows := connectionRows(shown)
	printConnectionTable(rows)
	logx.Info("%s", connectionSummary(rows, len(filtered)))
	return 0
}

// connectionSummary counts the classes of the printed rows and names the pool
// they came from when the limit cut the list.
func connectionSummary(rows []connectionRow, total int) string {
	proxied := 0
	for _, r := range rows {
		if !r.direct {
			proxied++
		}
	}
	classes := fmt.Sprintf("%d proxied, %d direct", proxied, len(rows)-proxied)
	if len(rows) < total {
		return fmt.Sprintf("showing %d of %d connections, %s", len(rows), total, classes)
	}
	return fmt.Sprintf("%d connections, %s", len(rows), classes)
}

// limitConnections cuts a list to its first count entries, a count of 0 or a
// list no longer than the count keeping everything.
func limitConnections(conns []ipc.ConnectionInfo, limit int) []ipc.ConnectionInfo {
	if limit <= 0 || len(conns) <= limit {
		return conns
	}
	return conns[:limit]
}

// parseConnectionsFlags reads the connection list flags and rejects both
// class flags at once.
func parseConnectionsFlags(args []string) (connectionsFlags, error) {
	var flags connectionsFlags
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--json":
			flags.json = true
		case arg == "--direct":
			flags.direct = true
		case arg == "--proxy":
			flags.proxy = true
		case arg == "-n":
			if i+1 >= len(args) {
				return flags, fmt.Errorf("-n needs a count")
			}
			i++
			n, err := parseLimit(args[i])
			if err != nil {
				return flags, err
			}
			flags.limit = n
		case strings.HasPrefix(arg, "-n="):
			n, err := parseLimit(strings.TrimPrefix(arg, "-n="))
			if err != nil {
				return flags, err
			}
			flags.limit = n
		default:
			return flags, fmt.Errorf("unexpected argument %q", arg)
		}
	}
	if flags.direct && flags.proxy {
		return flags, fmt.Errorf("--direct and --proxy cannot be used together")
	}
	return flags, nil
}

// parseLimit reads one connection count and rejects anything below 1.
func parseLimit(text string) (int, error) {
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("-n needs a count, got %q", text)
	}
	if n < 1 {
		return 0, fmt.Errorf("-n needs a count above 0")
	}
	return n, nil
}

// filterConnections keeps the connections of one class when a class flag is set.
func filterConnections(conns []ipc.ConnectionInfo, flags connectionsFlags) []ipc.ConnectionInfo {
	if !flags.direct && !flags.proxy {
		return conns
	}
	out := make([]ipc.ConnectionInfo, 0, len(conns))
	for _, c := range conns {
		if c.Direct == flags.direct {
			out = append(out, c)
		}
	}
	return out
}

// printConnectionsJSON writes the connections as one indented JSON array.
func printConnectionsJSON(conns []ipc.ConnectionInfo) int {
	data, err := json.MarshalIndent(conns, "", "  ")
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	fmt.Println(string(data))
	return 0
}

// connectionRows turns the connection snapshot into printable table rows.
func connectionRows(conns []ipc.ConnectionInfo) []connectionRow {
	rows := make([]connectionRow, 0, len(conns))
	for _, c := range conns {
		rows = append(rows, connectionRow{
			cells: []string{
				c.Network,
				c.Host,
				chainText(c.Chain),
				ruleText(c.Rule, c.Payload),
				fmtBytes(uint64(c.Upload)),
				fmtBytes(uint64(c.Download)),
			},
			direct: c.Direct,
		})
	}
	return rows
}

// printConnectionTable draws the header row and one row per connection, the
// chain cell in green when the kernel carries the connection directly.
func printConnectionTable(rows []connectionRow) {
	widths := make([]int, len(connectionColumns))
	for i, name := range connectionColumns {
		widths[i] = cellWidth.StringWidth(name)
	}
	for _, r := range rows {
		for i, cell := range r.cells {
			if w := cellWidth.StringWidth(cell); w > widths[i] {
				widths[i] = w
			}
		}
	}
	fmt.Printf("\n%s%s%s\n", colorBold+colorMauve, connectionLine(connectionColumns, widths, -1, ""), colorReset)
	for _, r := range rows {
		accent := colorBlue
		if r.direct {
			accent = colorGreen
		}
		fmt.Println(connectionLine(r.cells, widths, chainColumn, accent))
	}
	fmt.Println()
}

// connectionLine pads one row of cells to the column widths and joins them
// with two spaces. A cell of the accent index wears one color, the padding of
// that cell counted on the plain text so the escapes never shift a column.
func connectionLine(cells []string, widths []int, accent int, accentColor string) string {
	var b strings.Builder
	for i, cell := range cells {
		padded := padCell(cell, widths[i])
		if i == accent {
			padded = accentColor + padded + colorReset
		}
		b.WriteString(padded)
		if i < len(cells)-1 {
			b.WriteString("  ")
		}
	}
	return b.String()
}

// padCell right pads one cell to a column width.
func padCell(cell string, width int) string {
	return cell + strings.Repeat(" ", max(width-cellWidth.StringWidth(cell), 0))
}

// chainText joins a connection chain from the outer group to the exit node.
func chainText(chain []string) string {
	if len(chain) == 0 {
		return "-"
	}
	names := make([]string, 0, len(chain))
	for _, c := range slices.Backward(chain) {
		names = append(names, c)
	}
	return strings.Join(names, " > ")
}

// ruleText shows the rule a connection matched together with its payload.
func ruleText(rule, payload string) string {
	if rule == "" {
		return "-"
	}
	if payload == "" {
		return rule
	}
	return rule + "(" + payload + ")"
}

// fmtBytes formats a byte count with binary units.
func fmtBytes(b uint64) string {
	const (
		TB = 1 << 40
		GB = 1 << 30
		MB = 1 << 20
		KB = 1 << 10
	)
	switch {
	case b >= TB:
		return fmt.Sprintf("%.2fTB", float64(b)/float64(TB))
	case b >= GB:
		return fmt.Sprintf("%.1fGB", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.1fMB", float64(b)/float64(MB))
	case b >= KB:
		return fmt.Sprintf("%.1fKB", float64(b)/float64(KB))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

// printUsage renders the overview page.
func printUsage() {
	fmt.Printf(
		"\n%s%spx%s — minimal mihomo controller\n\n"+
			"%sUSAGE:%s\n"+
			"  %spx%s\n"+
			"  %spx%s <command>\n\n"+
			"%sCOMMANDS:%s\n",
		colorBold, colorBlue, colorReset,
		colorBold+colorMauve, colorReset,
		colorBlue, colorReset,
		colorBlue, colorReset,
		colorBold+colorMauve, colorReset,
	)
	width := 0
	for _, c := range commands {
		if len(c.name) > width {
			width = len(c.name)
		}
	}
	for _, c := range commands {
		fmt.Printf("  %s%s%s %s\n", colorGreen, c.name+strings.Repeat(" ", width-len(c.name)), colorReset, c.summary)
	}
	flags := [][2]string{
		{"-h, --help", "Show this help page"},
		{"-v, -V, --version", "Show the version"},
	}
	fmt.Printf("\n%sOPTIONS:%s\n", colorBold+colorMauve, colorReset)
	flagWidth := 0
	for _, f := range flags {
		if len(f[0]) > flagWidth {
			flagWidth = len(f[0])
		}
	}
	for _, f := range flags {
		fmt.Printf("  %s%s%s %s\n", colorYellow,
			f[0]+strings.Repeat(" ", flagWidth-len(f[0])), colorReset, f[1])
	}
	fmt.Println()
}

// printCommandUsage renders one subcommand page.
func printCommandUsage(c command) {
	fmt.Printf(
		"\n%s%spx %s%s — %s%s\n\n"+
			"%sUSAGE:%s\n"+
			"  %s%s%s\n",
		colorBold, colorBlue, c.name, colorReset, c.summary, colorReset,
		colorBold+colorMauve, colorReset,
		colorBlue, c.usage, colorReset,
	)
	if len(c.options) > 0 {
		fmt.Printf("\n%sOPTIONS:%s\n", colorBold+colorMauve, colorReset)
		width := 0
		for _, o := range c.options {
			if len(o[0]) > width {
				width = len(o[0])
			}
		}
		for _, o := range c.options {
			fmt.Printf("  %s%s%s %s\n", colorYellow,
				o[0]+strings.Repeat(" ", width-len(o[0])), colorReset, o[1])
		}
	}
	if list := examples[c.name]; len(list) > 0 {
		fmt.Printf("\n%sEXAMPLES:%s\n", colorBold+colorMauve, colorReset)
		for _, e := range list {
			fmt.Printf("  %s%s%s\n", colorBlue, e, colorReset)
		}
	}
	fmt.Println()
}
