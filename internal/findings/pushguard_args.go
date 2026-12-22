package findings

import (
	"path/filepath"
	"strings"
)

// ParsedGitPush is what ParseGitPushArgs extracts from a raw git invocation's argv.
type ParsedGitPush struct {
	IsPush     bool
	Subcmd     string   // raw subcommand when not "push" (used to check git aliases)
	SubcmdArgs []string // args after Subcmd
	ConfigArgs []string // global -c / --config-env args to forward to git subprocesses
	Dir        string
	GitDir     string
	WorkTree   string
	Remote     string // explicit positional remote or --repo value
	Skip       bool   // delete-only, tags-only, dry-run, help, or ambiguous option left for git
	All        bool   // --all, --branches or --mirror
	Refspecs   []string
}

var gitGlobalValueFlags = map[string]bool{
	"-C":             true,
	"-c":             true,
	"--git-dir":      true,
	"--work-tree":    true,
	"--namespace":    true,
	"--config-env":   true,
	"--attr-source":  true,
	"--super-prefix": true,
}

var gitGlobalInfoFlags = map[string]bool{
	"-v":          true,
	"--version":   true,
	"-h":          true,
	"--help":      true,
	"--html-path": true,
	"--man-path":  true,
	"--info-path": true,
}

// pushLongOptions lists the long options accepted by `git push` (both positive and --no-* forms)
// so unique abbreviated prefixes resolve identically to git and ambiguous prefixes are left for git
// to reject.
var pushLongOptions = []string{
	"--verbose", "--no-verbose",
	"--quiet", "--no-quiet",
	"--repo", "--no-repo",
	"--all", "--no-all",
	"--branches", "--no-branches",
	"--mirror", "--no-mirror",
	"--delete", "--no-delete",
	"--tags", "--no-tags",
	"--dry-run", "--no-dry-run",
	"--porcelain", "--no-porcelain",
	"--force", "--no-force",
	"--force-with-lease", "--no-force-with-lease",
	"--force-if-includes", "--no-force-if-includes",
	"--recurse-submodules", "--no-recurse-submodules",
	"--thin", "--no-thin",
	"--receive-pack", "--no-receive-pack",
	"--exec", "--no-exec",
	"--set-upstream", "--no-set-upstream",
	"--progress", "--no-progress",
	"--prune", "--no-prune",
	"--verify", "--no-verify",
	"--follow-tags", "--no-follow-tags",
	"--signed", "--no-signed",
	"--atomic", "--no-atomic",
	"--push-option", "--no-push-option",
	"--ipv4", "--no-ipv4",
	"--ipv6", "--no-ipv6",
	"--help",
}

var pushValueFlags = map[string]bool{
	"--repo":         true,
	"--receive-pack": true,
	"--exec":         true,
	"--push-option":  true,
	"-o":             true,
}

// commonGitBuiltins lists standard git subcommands that shadow aliases in git itself, so we never
// spawn `git config --get alias.<cmd>` for them. Keep this list aligned with the POSIX sh wrapper
// in assets/hosts/pi/tsp.ts.
var commonGitBuiltins = map[string]bool{
	"add": true, "am": true, "apply": true, "archive": true,
	"bisect": true, "blame": true, "branch": true, "bundle": true,
	"cat-file": true, "check-attr": true, "check-ignore": true, "checkout": true,
	"cherry": true, "cherry-pick": true, "clean": true, "clone": true,
	"commit": true, "commit-tree": true, "config": true, "count-objects": true,
	"describe": true, "diff": true, "diff-files": true, "diff-index": true, "diff-tree": true,
	"fetch": true, "fmt-merge-msg": true, "for-each-ref": true, "format-patch": true, "fsck": true,
	"gc": true, "grep": true,
	"hash-object": true, "help": true,
	"index-pack": true, "init": true,
	"log": true, "ls-files": true, "ls-remote": true, "ls-tree": true,
	"maintenance": true, "merge": true, "merge-base": true, "merge-file": true, "mktree": true, "mv": true,
	"name-rev": true, "notes": true,
	"pack-refs": true, "prune": true, "pull": true,
	"range-diff": true, "read-tree": true, "rebase": true, "reflog": true, "remote": true,
	"rerere": true, "reset": true, "restore": true, "rev-list": true, "rev-parse": true,
	"revert": true, "rm": true,
	"shortlog": true, "show": true, "show-ref": true, "sparse-checkout": true, "stash": true,
	"status": true, "stripspace": true, "submodule": true, "switch": true, "symbolic-ref": true,
	"tag":            true,
	"unpack-objects": true, "update-index": true, "update-ref": true,
	"var": true, "verify-commit": true, "verify-tag": true, "version": true,
	"whatchanged": true, "worktree": true, "write-tree": true,
}

func isCommonGitBuiltin(cmd string) bool {
	return commonGitBuiltins[cmd]
}

// resolvePushLongOption matches name against pushLongOptions by exact match first, then unique
// prefix. It returns ambiguous=true when two or more options share the prefix, and "" when no
// known option matches.
func resolvePushLongOption(name string) (canonical string, ambiguous bool) {
	if !strings.HasPrefix(name, "--") || name == "--" {
		return "", false
	}
	var matches []string
	for _, opt := range pushLongOptions {
		if opt == name {
			return opt, false
		}
		if strings.HasPrefix(opt, name) {
			matches = append(matches, opt)
		}
	}
	if len(matches) == 1 {
		return matches[0], false
	}
	if len(matches) > 1 {
		return "", true
	}
	return "", false
}

// ParseGitPushArgs parses git's global options and, when the subcommand is push, parses push flags
// and refspecs without calling git. For non-builtin subcommands it populates Subcmd and SubcmdArgs
// so PushGuard can check git aliases.
func ParseGitPushArgs(args []string) ParsedGitPush {
	dir := "."
	var gitDir, workTree string
	var configArgs []string
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			break
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasEq := strings.Cut(a, "=")
			if gitGlobalInfoFlags[name] {
				return ParsedGitPush{}
			}
			if name == "--exec-path" && !hasEq {
				return ParsedGitPush{}
			}
			if gitGlobalValueFlags[name] {
				if !hasEq {
					if i+1 >= len(args) {
						return ParsedGitPush{}
					}
					i++
					val = args[i]
				}
				switch name {
				case "--git-dir":
					gitDir = val
				case "--work-tree":
					workTree = val
				case "--config-env":
					configArgs = append(configArgs, "--config-env", val)
				}
			}
			i++
			continue
		}
		// Short option cluster (e.g. -C dir, -Cdir, -pC dir, -c k=v, -h, -v).
		cluster := a[1:]
		for j := 0; j < len(cluster); j++ {
			ch := cluster[j]
			if ch == 'h' || ch == 'v' {
				return ParsedGitPush{}
			}
			if ch == 'C' || ch == 'c' {
				var val string
				if j+1 < len(cluster) {
					val = cluster[j+1:]
				} else {
					if i+1 >= len(args) {
						return ParsedGitPush{}
					}
					i++
					val = args[i]
				}
				if ch == 'C' {
					dir = joinGitDir(dir, val)
				} else {
					configArgs = append(configArgs, "-c", val)
				}
				break
			}
		}
		i++
	}
	if i >= len(args) {
		return ParsedGitPush{}
	}
	subcmd := args[i]
	if subcmd != "push" {
		return ParsedGitPush{
			Subcmd:     subcmd,
			SubcmdArgs: args[i+1:],
			ConfigArgs: configArgs,
			Dir:        dir,
			GitDir:     gitDir,
			WorkTree:   workTree,
		}
	}
	return parsePushSubcommand(args[i+1:], dir, gitDir, workTree, configArgs)
}

func joinGitDir(base, next string) string {
	if next == "" {
		return base
	}
	if filepath.IsAbs(next) {
		return filepath.Clean(next)
	}
	if base == "" || base == "." {
		return filepath.Clean(next)
	}
	return filepath.Clean(filepath.Join(base, next))
}

func parsePushSubcommand(args []string, dir, gitDir, workTree string, configArgs []string) ParsedGitPush {
	parsed := ParsedGitPush{
		IsPush:     true,
		Dir:        dir,
		GitDir:     gitDir,
		WorkTree:   workTree,
		ConfigArgs: configArgs,
	}
	var all, tags, del, dryRun, help bool
	var repoVal string
	var pos []string
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		a := args[i]
		if afterDoubleDash {
			pos = append(pos, a)
			continue
		}
		if a == "--" {
			afterDoubleDash = true
			continue
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			rawName, val, hasEq := strings.Cut(a, "=")
			canon, ambiguous := resolvePushLongOption(rawName)
			if ambiguous {
				// Leave ambiguous options for git itself to reject with exit 129.
				parsed.Skip = true
				return parsed
			}
			name := rawName
			if canon != "" {
				name = canon
			}
			switch name {
			case "--all", "--branches", "--mirror":
				all = true
			case "--no-all", "--no-branches", "--no-mirror":
				all = false
			case "--tags":
				tags = true
			case "--no-tags":
				tags = false
			case "--delete":
				del = true
			case "--no-delete":
				del = false
			case "--dry-run":
				dryRun = true
			case "--no-dry-run":
				dryRun = false
			case "--help":
				help = true
			case "--repo":
				if hasEq {
					repoVal = val
				} else if i+1 < len(args) {
					i++
					repoVal = args[i]
				}
			case "--no-repo":
				repoVal = ""
			default:
				if pushValueFlags[name] && !hasEq && i+1 < len(args) {
					i++
				}
			}
			continue
		}
		cluster := a[1:]
		for j := 0; j < len(cluster); j++ {
			switch cluster[j] {
			case 'd':
				del = true
			case 'n':
				dryRun = true
			case 'h':
				help = true
			case 'o':
				if j+1 >= len(cluster) && i+1 < len(args) {
					i++
				}
				j = len(cluster) // rest of cluster is the -o value
			}
		}
	}

	// git-push(1): --repo=<repository> is equivalent to <repository>; positional takes precedence.
	if len(pos) == 0 {
		parsed.Remote = repoVal
	} else {
		parsed.Remote = pos[0]
		parsed.Refspecs = pos[1:]
	}
	parsed.All = all
	if help || dryRun || del || (tags && !all && len(parsed.Refspecs) == 0) {
		parsed.Skip = true
	}
	return parsed
}

// splitGitAliasArgs splits a git alias value using git's quoting rules (single quotes, double
// quotes with backslash escapes, and unquoted backslash escapes). Returns ok=false on unclosed quote.
func splitGitAliasArgs(s string) ([]string, bool) {
	var args []string
	var cur strings.Builder
	inWord := false
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inWord = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if inDouble {
			switch ch {
			case '"':
				inDouble = false
			case '\\':
				if i+1 < len(s) {
					i++
					next := s[i]
					switch next {
					case 'n':
						cur.WriteByte('\n')
					case 't':
						cur.WriteByte('\t')
					case 'b':
						cur.WriteByte('\b')
					case '\\', '"':
						cur.WriteByte(next)
					default:
						cur.WriteByte('\\')
						cur.WriteByte(next)
					}
				} else {
					cur.WriteByte('\\')
				}
			default:
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '\\':
			escaped = true
			inWord = true
		case '\'':
			inSingle = true
			inWord = true
		case '"':
			inDouble = true
			inWord = true
		case ' ', '\t', '\n', '\r':
			if inWord {
				args = append(args, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(ch)
			inWord = true
		}
	}
	if inSingle || inDouble || escaped {
		return nil, false
	}
	if inWord {
		args = append(args, cur.String())
	}
	return args, true
}

type shellAliasKind int

const (
	shellAliasNone shellAliasKind = iota
	shellAliasGit
	shellAliasOpaquePush
)

// parseShellAlias classifies a `!command` git alias. A single direct git command (including simple
// env/VAR=val/command/exec prefixes and static `sh -c` wrappers) without shell expansions is
// returned as shellAliasGit so PushGuard parses its real refspecs; any other shell alias mentioning
// `push` as a standalone word is treated conservatively as pushing HEAD.
func parseShellAlias(raw string, trailing []string) (shellAliasKind, []string) {
	body := strings.TrimSpace(strings.TrimPrefix(raw, "!"))
	if body == "" {
		return shellAliasNone, nil
	}
	hasShellMeta := strings.ContainsAny(body, "$`;|&<>\n\r()")
	if !hasShellMeta {
		if tokens, ok := splitGitAliasArgs(body); ok && len(tokens) > 0 {
			i := 0
			for i < len(tokens) {
				tok := tokens[i]
				if isEnvAssignment(tok) {
					i++
					continue
				}
				base := filepath.Base(tok)
				switch base {
				case "env":
					i++
					for i < len(tokens) {
						if tokens[i] == "--" {
							i++
							break
						}
						if (tokens[i] == "-u" || tokens[i] == "-C" || tokens[i] == "--unset" || tokens[i] == "--chdir") && i+1 < len(tokens) {
							i += 2
							continue
						}
						if strings.HasPrefix(tokens[i], "-") || isEnvAssignment(tokens[i]) {
							i++
							continue
						}
						break
					}
					continue
				case "command", "exec":
					i++
					for i < len(tokens) && tokens[i] == "--" {
						i++
						break
					}
					continue
				}
				break
			}
			if i >= len(tokens) {
				return shellAliasNone, nil
			}
			base := filepath.Base(tokens[i])
			if base == "git" {
				out := make([]string, 0, len(tokens)-i-1+len(trailing))
				out = append(out, tokens[i+1:]...)
				out = append(out, trailing...)
				return shellAliasGit, out
			}
			if (base == "sh" || base == "bash" || base == "dash" || base == "zsh" || base == "ksh") && i+2 < len(tokens) && tokens[i+1] == "-c" {
				// Without shell expansions, extra invocation args become $0/$1 and are not appended to the command.
				return parseShellAlias("!"+tokens[i+2], nil)
			}
			return shellAliasNone, nil
		}
	}
	if containsPushWord(body) {
		return shellAliasOpaquePush, nil
	}
	return shellAliasNone, nil
}

func isEnvAssignment(tok string) bool {
	name, _, ok := strings.Cut(tok, "=")
	if !ok || name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if (i == 0 && !isAlpha) || (i > 0 && !isAlpha && !isDigit) {
			return false
		}
	}
	return true
}

func containsPushWord(s string) bool {
	isWord := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
	}
	for i := 0; i <= len(s)-4; i++ {
		if s[i:i+4] != "push" {
			continue
		}
		leftOK := i == 0 || !isWord(s[i-1])
		rightOK := i+4 == len(s) || !isWord(s[i+4])
		if leftOK && rightOK {
			return true
		}
	}
	return false
}

// shellQuote renders s as a single safe POSIX shell word (leaving plain words unquoted for
// readability and single-quoting anything with spaces, quotes or shell metacharacters).
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '/' || c == ':' || c == '@' || c == '=' || c == '+' || c == '-' {
			continue
		}
		safe = false
		break
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
