package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/update"
	"apman.naz.ovh/internal/updater"
)

var usages = map[string]string{
	"install": "install [--move] [--replace] [--bin <name>] <file>...", "remove": "remove [--keep-file] <id>...", "list": "list [--json]", "info": "info [--json] <id>", "check": "check [--json] [id...]", "update": "update [--all] [id...]", "set-source": "set-source <id> <update-info>", "link": "link [--remove] <id> [name]", "config": "config [set <key> <value>]", "register": "register [--yes] [--unregister]", "version": "version",
}

const help = `Usage: apman <command> [options]

Commands:
  install     Install AppImages
  remove      Remove installed AppImages
  list        List installed AppImages
  info        Show app information
  check       Check for updates
  update      Update installed AppImages
  set-source  Set an app's update source
  link        Create or remove a ~/.local/bin CLI symlink
  config      View or change configuration
  register    Register apman as the .AppImage file handler
  version     Show version
`

func run(args []string, out, errout io.Writer) int {
	return runWithInput(args, os.Stdin, out, errout)
}

func runWithInput(args []string, in io.Reader, out, errout io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, help)
		return 0
	}
	name := args[0]
	if _, ok := usages[name]; !ok {
		fmt.Fprintf(errout, "Unknown command: %s\nUsage: apman <command> [options]\n", name)
		return 2
	}
	fs := commandFlags(name, errout)
	var move, replace, keep, jsonFlag, all, yes, unregister, removeLink *bool
	var binName *string
	switch name {
	case "install":
		move = fs.Bool("move", false, "")
		replace = fs.Bool("replace", false, "")
		binName = fs.String("bin", "", "")
	case "remove":
		keep = fs.Bool("keep-file", false, "")
	case "list", "info", "check":
		jsonFlag = fs.Bool("json", false, "")
	case "update":
		all = fs.Bool("all", false, "")
	case "link":
		removeLink = fs.Bool("remove", false, "")
	case "register":
		yes = fs.Bool("yes", false, "")
		unregister = fs.Bool("unregister", false, "")
	}
	var pos []string
	rest := args[1:]
	for len(rest) > 0 {
		if e := fs.Parse(rest); e != nil {
			if !errors.Is(e, flag.ErrHelp) {
				fs.Usage()
			}
			return 2
		}
		a := fs.Args()
		if len(a) == 0 {
			break
		}
		pos = append(pos, a[0])
		rest = a[1:]
	}
	valid := true
	switch name {
	case "install":
		valid = len(pos) > 0
		if valid && *binName != "" && len(pos) > 1 {
			fmt.Fprintln(errout, "--bin can only be used when installing a single file")
			valid = false
		}
	case "remove":
		valid = len(pos) > 0
	case "list", "version", "register":
		valid = len(pos) == 0
	case "info":
		valid = len(pos) == 1
	case "update":
		valid = (*all && len(pos) == 0) || (!*all && len(pos) > 0)
	case "set-source":
		valid = len(pos) == 2
	case "link":
		valid = (*removeLink && len(pos) == 1) || (!*removeLink && (len(pos) == 1 || len(pos) == 2))
	case "config":
		valid = len(pos) == 0 || len(pos) == 3 && pos[0] == "set"
	}
	if !valid {
		fs.Usage()
		return 2
	}
	switch name {
	case "install":
		return install(pos, *move, *replace, *binName, out, errout)
	case "remove":
		return remove(pos, *keep, out, errout)
	case "list":
		return list(*jsonFlag, out, errout)
	case "info":
		return info(pos[0], *jsonFlag, out, errout)
	case "check":
		return check(pos, *jsonFlag, out, errout)
	case "update":
		return updateApps(pos, *all, out, errout)
	case "set-source":
		return setSource(pos[0], pos[1], out, errout)
	case "link":
		return linkApp(pos, *removeLink, out, errout)
	case "config":
		return config(pos, out, errout)
	case "register":
		return registerHandler(*yes, *unregister, in, out, errout)
	default:
		fmt.Fprintf(out, "apman %s\n", version)
		return 0
	}
}
func commandFlags(name string, w io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(w)
	f.Usage = func() { fmt.Fprintf(w, "Usage: apman %s\n", usages[name]) }
	return f
}
func open(w io.Writer) *integrate.Manager {
	m, e := integrate.Open()
	if e != nil {
		fmt.Fprintln(w, e)
	}
	return m
}
func value(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
func jsonOut(w io.Writer, v any) { e := json.NewEncoder(w); e.SetIndent("", "  "); _ = e.Encode(v) }
func install(files []string, move, replace bool, binName string, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	u := updater.New(m)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	code := 0
	for _, file := range files {
		opt := integrate.InstallOptions{Move: move, BinName: binName}
		a, e := m.Install(file, opt)
		replaced := false
		if e != nil {
			var already *integrate.AlreadyInstalledError
			if errors.As(e, &already) {
				if replace {
					a, e = m.ReplaceWithOptions(already.ID, file, opt)
					if e == nil {
						replaced = true
					}
				}
				if e != nil {
					if errors.As(e, &already) {
						fmt.Fprintf(errout, "%s: already installed as %s\n", file, already.ID)
					} else {
						fmt.Fprintf(errout, "%s: %v\n", file, e)
					}
					code = 1
					continue
				}
			} else {
				fmt.Fprintf(errout, "%s: %v\n", file, e)
				code = 1
				continue
			}
		}
		if replaced {
			fmt.Fprintf(out, "Replaced %s %s as %s\n", a.Name, value(a.Version, "(no version)"), a.ID)
		} else {
			fmt.Fprintf(out, "Installed %s %s as %s\n", a.Name, value(a.Version, "(no version)"), a.ID)
		}
		if a.BinLink != "" {
			fmt.Fprintf(out, "  CLI command: %s (%s)\n", filepath.Base(a.BinLink), a.BinLink)
			if !integrate.IsBinDirInPATH(m.Paths.BinDir) {
				fmt.Fprintf(out, "  note: add %s to PATH to run %s directly\n", m.Paths.BinDir, filepath.Base(a.BinLink))
			}
		}
		if a.UpdateInfo != "" {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			c := u.CheckOne(cctx, a)
			cancel()
			if c.Status == updater.StatusAvailable && c.Result != nil {
				fmt.Fprintf(out, "  update available: %s\n", value(c.Result.Version, c.Result.FileName))
			}
		}
	}
	return code
}
func remove(ids []string, keep bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	code := 0
	for _, id := range ids {
		if e := m.Remove(id, keep); e != nil {
			fmt.Fprintf(errout, "%s: %v\n", id, e)
			code = 1
		} else {
			fmt.Fprintf(out, "Removed %s\n", id)
		}
	}
	return code
}
func list(asJSON bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	apps := m.DB.List()
	if apps == nil {
		apps = []store.App{}
	}
	if asJSON {
		jsonOut(out, struct {
			SchemaVersion int         `json:"schema_version"`
			Apps          []store.App `json:"apps"`
		}{1, apps})
		return 0
	}
	if len(apps) == 0 {
		fmt.Fprintln(out, "No AppImages installed.")
		return 0
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tVERSION\tSOURCE")
	for _, a := range apps {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.ID, a.Name, value(a.Version, "-"), value(strings.SplitN(a.UpdateInfo, "|", 2)[0], "-"))
	}
	_ = w.Flush()
	return 0
}
func info(id string, asJSON bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	a, ok := m.DB.Get(id)
	if !ok {
		fmt.Fprintf(errout, "%s: %v\n", id, integrate.ErrNotInstalled)
		return 1
	}
	if asJSON {
		jsonOut(out, a)
		return 0
	}
	source := value(a.UpdateInfo, "-")
	if a.UpdateInfoUser {
		source += " (set by user)"
	}
	cliCmd := "-"
	if a.BinLink != "" {
		cliCmd = fmt.Sprintf("%s (%s)", filepath.Base(a.BinLink), a.BinLink)
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, p := range [][2]string{{"ID", a.ID}, {"Name", a.Name}, {"Version", a.Version}, {"Arch", a.Arch}, {"Path", a.Path}, {"Desktop file", a.DesktopFile}, {"Icon", a.IconFile}, {"CLI command", cliCmd}, {"Update source", source}, {"Installed", a.InstalledAt.Format(time.RFC3339)}, {"Updated", a.UpdatedAt.Format(time.RFC3339)}} {
		fmt.Fprintf(w, "%s:\t%s\n", p[0], p[1])
	}
	_ = w.Flush()
	return 0
}

func linkApp(pos []string, remove bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	id := pos[0]
	if remove {
		if _, err := m.SetBinLink(id, ""); err != nil {
			fmt.Fprintln(errout, err)
			return 1
		}
		fmt.Fprintf(out, "Removed CLI command for %s\n", id)
		return 0
	}
	cmdName := id
	if len(pos) == 2 {
		cmdName = pos[1]
	}
	a, err := m.SetBinLink(id, cmdName)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	fmt.Fprintf(out, "Linked %s -> %s\n", filepath.Base(a.BinLink), a.BinLink)
	if !integrate.IsBinDirInPATH(m.Paths.BinDir) {
		fmt.Fprintf(out, "Note: add %s to PATH to run %s directly\n", m.Paths.BinDir, filepath.Base(a.BinLink))
	}
	return 0
}

type checkJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Current string `json:"current_version"`
	Latest  string `json:"latest_version"`
	Status  string `json:"status"`
	Error   string `json:"error"`
	URL     string `json:"download_url"`
}

func latest(c updater.Check) string {
	if c.Result == nil {
		return ""
	}
	return value(c.Result.Version, c.Result.FileName)
}
func check(ids []string, asJSON bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	checks := updater.New(m).CheckAll(ctx, ids)
	rows := make([]checkJSON, 0, len(checks))
	failures := 0
	for _, c := range checks {
		r := checkJSON{ID: c.App.ID, Name: c.App.Name, Current: c.App.Version, Latest: latest(c), Status: c.Status.String()}
		if c.Err != nil {
			r.Error = c.Err.Error()
		}
		if c.Result != nil {
			r.URL = c.Result.URL
		}
		rows = append(rows, r)
		if c.Status == updater.StatusError {
			failures++
		}
	}
	if asJSON {
		jsonOut(out, struct {
			SchemaVersion int         `json:"schema_version"`
			Results       []checkJSON `json:"results"`
		}{1, rows})
	} else {
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tCURRENT\tLATEST\tSTATUS")
		for _, r := range rows {
			s := r.Status
			if r.Error != "" {
				s += ": " + r.Error
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.ID, value(r.Current, "-"), value(r.Latest, "-"), s)
		}
		_ = w.Flush()
	}
	if len(checks) > 0 && failures == len(checks) {
		return 1
	}
	return 0
}
func updateApps(ids []string, all bool, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	u := updater.New(m)
	checks := u.CheckAll(ctx, ids)
	code := 0
	available := false
	f, ok := errout.(*os.File)
	terminal := false
	if ok {
		if st, e := f.Stat(); e == nil {
			terminal = st.Mode()&os.ModeCharDevice != 0
		}
	}
	for _, c := range checks {
		id := c.App.ID
		if c.Status == updater.StatusUpToDate {
			if !all {
				fmt.Fprintf(out, "%s is up to date\n", id)
			}
			continue
		}
		if c.Status != updater.StatusAvailable {
			if !all {
				fmt.Fprintf(errout, "%s: %s: %v\n", id, c.Status.String(), c.Err)
				code = 1
			}
			continue
		}
		available = true
		phase := ""
		printed := false
		applied, e := u.Apply(ctx, c, func(p updater.Progress) {
			if terminal {
				fmt.Fprintf(errout, "\r%s: %s", id, p.Phase)
				if p.Total > 0 {
					fmt.Fprintf(errout, " %d%%", p.Done*100/p.Total)
				}
				printed = true
			} else if p.Phase != phase {
				fmt.Fprintf(errout, "%s: %s\n", id, p.Phase)
				phase = p.Phase
			}
		})
		if terminal && printed {
			fmt.Fprintln(errout)
		}
		if e != nil {
			fmt.Fprintf(errout, "%s: %v\n", id, e)
			code = 1
			continue
		}
		fmt.Fprintf(out, "Updated %s %s -> %s ", id, value(c.App.Version, "?"), value(applied.App.Version, "?"))
		if applied.Delta {
			fmt.Fprintf(out, "(delta: reused %.1f MB, downloaded %.1f MB)\n", float64(applied.Stats.Reused)/1e6, float64(applied.Downloaded)/1e6)
		} else {
			fmt.Fprintf(out, "(full download: %.1f MB)\n", float64(applied.Downloaded)/1e6)
		}
	}
	if all && !available {
		fmt.Fprintln(out, "All apps are up to date.")
	}
	return code
}
func setSource(id, source string, out, errout io.Writer) int {
	if source != "" {
		if _, e := update.Parse(source); e != nil {
			fmt.Fprintln(errout, e)
			fmt.Fprintln(errout, "Formats:\n  zsync|<url>\n  gh-releases-zsync|<owner>|<repo>|<tag>|<pattern>\n  github|<owner>|<repo>|<pattern>\n  gitlab|<host>|<project/path>|<pattern>\n  forgejo|<host>|<owner>|<repo>|<pattern>\n  static|<url>")
			return 2
		}
	}
	m := open(errout)
	if m == nil {
		return 1
	}
	a, e := m.SetUpdateInfo(id, source)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 1
	}
	if source == "" {
		source = "embedded (" + value(a.UpdateInfo, "none") + ")"
	}
	fmt.Fprintf(out, "Update source for %s: %s\n", id, source)
	return 0
}
func config(args []string, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	if len(args) == 0 {
		fmt.Fprintf(out, "Config file: %s\napps-dir: %s\nkeep-old-versions: %t\ncheck-on-startup: %t\n", m.Paths.ConfigFile, m.Paths.AppsDir, m.Config.KeepOldVersions, m.Config.CheckOnStartup)
		return 0
	}
	key, val := args[1], args[2]
	c, e := store.LoadConfig(m.Paths.ConfigFile)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 1
	}
	switch key {
	case "apps-dir":
		if val != "" && !filepath.IsAbs(val) && !strings.HasPrefix(val, "~/") {
			fmt.Fprintln(errout, "apps-dir must be absolute or start with ~/")
			commandFlags("config", errout).Usage()
			return 2
		}
		c.AppsDir = val
	case "keep-old-versions", "check-on-startup":
		b, err := strconv.ParseBool(val)
		if err != nil {
			fmt.Fprintln(errout, err)
			commandFlags("config", errout).Usage()
			return 2
		}
		if key == "keep-old-versions" {
			c.KeepOldVersions = b
		} else {
			c.CheckOnStartup = b
		}
	default:
		fmt.Fprintf(errout, "unknown config key: %s\n", key)
		commandFlags("config", errout).Usage()
		return 2
	}
	if e = store.SaveConfig(m.Paths.ConfigFile, c); e != nil {
		fmt.Fprintln(errout, e)
		return 1
	}
	fmt.Fprintf(out, "Set %s = %s\n", key, val)
	return 0
}

func registerHandler(yes, unregister bool, in io.Reader, out, errout io.Writer) int {
	m := open(errout)
	if m == nil {
		return 1
	}
	if unregister {
		if err := m.UnregisterFileHandler(); err != nil {
			fmt.Fprintln(errout, err)
			return 1
		}
		fmt.Fprintln(out, "Removed apman .AppImage file handler.")
		return 0
	}
	if !yes {
		fmt.Fprint(out, "Register apman as the default handler for .AppImage files? [y/N]: ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(out, "Canceled.")
			return 0
		}
	}
	if err := m.RegisterFileHandler(""); err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	cfg := m.Config
	if loaded, err := store.LoadConfig(m.Paths.ConfigFile); err == nil {
		cfg = loaded
	}
	cfg.FileHandlerPrompted = true
	if err := store.SaveConfig(m.Paths.ConfigFile, cfg); err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	fmt.Fprintln(out, "Registered apman as the handler for .AppImage files.")
	return 0
}
