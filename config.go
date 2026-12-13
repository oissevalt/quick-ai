package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Program struct {
		Backend string `toml:"backend"`
		Model   string `toml:"model"`
		Parameters
	} `toml:"program"`
	// Each context is a table with a `template` string; every other key is
	// passed to the template as data.
	Context   map[string]map[string]any `toml:"context"`
	Templates []Template                `toml:"templates"`
}

type Template struct {
	Name       string     `toml:"name"`
	Aliases    []string   `toml:"aliases"` // other names the template answers to
	Prompt     string     `toml:"prompt"`
	Model      string     `toml:"model"` // overrides program.model; --model overrides both
	Append     []string   `toml:"append"`
	Parameters Parameters `toml:"parameters"`
	// Regular expressions; the response fails if any of them matches.
	FailIf []string `toml:"fail_if"`
	// Regular expressions; the response fails unless at least one of them
	// matches. Empty means no requirement.
	Expect []string `toml:"expect"`
	// nil: warn on an empty response; true: fail; false: say nothing.
	FailEmptyOrEOF *bool `toml:"fail_empty_or_eof"`
}

func (t *Template) failPatterns() ([]*regexp.Regexp, error) {
	return t.compilePatterns("fail_if", t.FailIf)
}

func (t *Template) expectPatterns() ([]*regexp.Regexp, error) {
	return t.compilePatterns("expect", t.Expect)
}

func (t *Template) compilePatterns(key string, patterns []string) ([]*regexp.Regexp, error) {
	res := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("template %q, %s %q: %w", t.Name, key, p, err)
		}
		res[i] = re
	}
	return res, nil
}

func loadConfig(path string) (*Config, error) {
	var c Config
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		return nil, err
	}
	if u := md.Undecoded(); len(u) > 0 {
		warnf("unknown keys in %s: %v", path, u)
	}
	if err := c.checkTemplateNames(); err != nil {
		return nil, err
	}
	return &c, nil
}

// calls returns every name the template can be invoked by: its name, then
// its aliases, without repeats.
func (t *Template) calls() []string {
	calls := []string{t.Name}
	for _, a := range t.Aliases {
		if !slices.Contains(calls, a) {
			calls = append(calls, a)
		}
	}
	return calls
}

// checkTemplateNames makes sure no two templates share a name or alias. A
// template repeating its own name among its aliases is fine.
func (c *Config) checkTemplateNames() error {
	owner := map[string]string{}
	for i := range c.Templates {
		t := &c.Templates[i]
		for _, n := range t.calls() {
			if other, ok := owner[n]; ok {
				if other == t.Name {
					return fmt.Errorf("there are more than one template named %q", n)
				}
				return fmt.Errorf("templates %q and %q both answer to %q", other, t.Name, n)
			}
			owner[n] = t.Name
		}
	}
	return nil
}

func (c *Config) templateNames() []string {
	names := make([]string, len(c.Templates))
	for i := range c.Templates {
		names[i] = c.Templates[i].Name
	}
	return names
}

// templateCalls lists every name and alias, for completions.
func (c *Config) templateCalls() []string {
	var calls []string
	for i := range c.Templates {
		calls = append(calls, c.Templates[i].calls()...)
	}
	return calls
}

func (c *Config) findTemplate(name string) (*Template, error) {
	for i := range c.Templates {
		if slices.Contains(c.Templates[i].calls(), name) {
			return &c.Templates[i], nil
		}
	}
	return nil, fmt.Errorf("template %q not found (available: %s)", name, strings.Join(c.templateNames(), ", "))
}

// systemPrompt returns the template's prompt with all `append` entries
// resolved and attached.
func (c *Config) systemPrompt(t *Template) (string, error) {
	parts := []string{strings.TrimSpace(t.Prompt)}
	for _, entry := range t.Append {
		kind, arg, _ := strings.Cut(entry, ":")
		resolve, ok := appendKinds[kind]
		if !ok {
			return "", fmt.Errorf("template %q, append %q: unknown kind %q", t.Name, entry, kind)
		}
		s, err := resolve(c, arg)
		// A failed entry is skipped with a warning rather than fatal, so a
		// broken append never blocks the request.
		if err != nil {
			warnf("append %q failed, skipped: %v", entry, err)
			continue
		}
		if s = strings.TrimSpace(s); s == "" {
			infof("append %q resolved to nothing, skipped", entry)
			continue
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n\n"), nil
}

// appendKinds resolves each kind of `append` entry from the text after its
// colon, such as "s" in "uname:s".
var appendKinds = map[string]func(c *Config, arg string) (string, error){
	"uname":   func(_ *Config, arg string) (string, error) { return appendUname(arg) },
	"env":     func(_ *Config, arg string) (string, error) { return appendEnv(arg), nil },
	"time":    func(_ *Config, arg string) (string, error) { return appendTime(arg) },
	"os":      func(_ *Config, arg string) (string, error) { return appendOS(arg) },
	"context": (*Config).renderContext,
}

func appendUname(opts string) (string, error) {
	args := []string{}
	for _, r := range opts {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return "", fmt.Errorf("invalid uname option %q", r)
		}
	}
	cmd := "uname"
	if opts != "" {
		args = append(args, "-"+opts)
		cmd += " -" + opts
	}
	out, err := exec.Command("uname", args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", cmd, err)
	}
	return fmt.Sprintf("Output of `%s`: %s", cmd, strings.TrimSpace(string(out))), nil
}

// namedTimeLayouts maps the names of Go's predefined layouts to their values,
// so `time:RFC3339` works as well as `time:2006-01-02T15:04:05Z07:00`.
var namedTimeLayouts = map[string]string{
	"Layout":      time.Layout,
	"ANSIC":       time.ANSIC,
	"UnixDate":    time.UnixDate,
	"RubyDate":    time.RubyDate,
	"RFC822":      time.RFC822,
	"RFC822Z":     time.RFC822Z,
	"RFC850":      time.RFC850,
	"RFC1123":     time.RFC1123,
	"RFC1123Z":    time.RFC1123Z,
	"RFC3339":     time.RFC3339,
	"RFC3339Nano": time.RFC3339Nano,
	"Kitchen":     time.Kitchen,
	"Stamp":       time.Stamp,
	"StampMilli":  time.StampMilli,
	"StampMicro":  time.StampMicro,
	"StampNano":   time.StampNano,
	"DateTime":    time.DateTime,
	"DateOnly":    time.DateOnly,
	"TimeOnly":    time.TimeOnly,
}

// appendTime formats the current local time with a Go layout, either one of
// the predefined names or a reference-time layout such as "2006-01-02 15:04".
func appendTime(layout string) (string, error) {
	if named, ok := namedTimeLayouts[layout]; ok {
		layout = named
	}
	if layout == "" {
		return "", fmt.Errorf("missing time layout")
	}
	// A layout without any reference-time element formats to itself, which
	// is almost certainly a typo, e.g. "RFC3339" misspelled.
	ref := time.Date(2001, 2, 3, 4, 5, 6, 0, time.FixedZone("ZZZ", 7*3600))
	if ref.Format(layout) == layout {
		return "", fmt.Errorf("invalid time layout %q", layout)
	}
	return "Current time is: " + time.Now().Format(layout), nil
}

// appendEnv looks the variable up case-insensitively, preferring an exact
// match, then the upper-case name.
func appendEnv(name string) string {
	key, val := lookupEnvFold(name)
	if val == "" {
		return ""
	}
	return fmt.Sprintf("Environment variable %s: %s", key, val)
}

// lookupEnvFold returns the variable's name as set and its value.
func lookupEnvFold(name string) (string, string) {
	for _, key := range []string{name, strings.ToUpper(name)} {
		if val, ok := os.LookupEnv(key); ok {
			return key, val
		}
	}
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, name) {
			return k, v
		}
	}
	return "", ""
}

var templateFuncs = template.FuncMap{"join": join}

// join is strings.Join that also accepts the []any TOML arrays decode into.
func join(v any, sep string) (string, error) {
	switch v := v.(type) {
	case []string:
		return strings.Join(v, sep), nil
	case []any:
		s := make([]string, len(v))
		for i, e := range v {
			s[i] = fmt.Sprint(e)
		}
		return strings.Join(s, sep), nil
	default:
		return "", fmt.Errorf("join: expected an array, got %T", v)
	}
}

func (c *Config) renderContext(name string) (string, error) {
	ctx, ok := c.Context[name]
	if !ok {
		return "", fmt.Errorf("[context.%s] is not defined", name)
	}
	src, ok := ctx["template"].(string)
	if !ok {
		return "", fmt.Errorf("[context.%s] needs a `template` string", name)
	}
	tmpl, err := template.New(name).Funcs(templateFuncs).Option("missingkey=error").Parse(src)
	if err != nil {
		return "", err
	}
	data := make(map[string]any, len(ctx))
	for k, v := range ctx {
		if k != "template" {
			data[k] = v
		}
	}
	var sb strings.Builder
	if err := tmpl.Execute(&sb, data); err != nil {
		return "", err
	}
	return sb.String(), nil
}
