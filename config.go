package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Config file: "name = value" per line, names as the command line flags,
// plus path (folder) and password (hash, refer to -setpass); lines starting with # are comments.
// Precedence: command line, config file, built-in default.

// flags without meaning in a config file
var configSkip = map[string]bool{ "c": true, "save": true, "setpass": true, "v": true, "vv": true }

// configPath returns the default location, empty if there is none
func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil { return "" }
	return filepath.Join(dir, "thumbnailer", "config")
}

// configLine splits a line into name and value; ok is false for blank lines and comments
func configLine(s string) (name, value string, ok bool, err error) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "\ufeff"))
	if s == "" || s[0] == '#' { return "", "", false, nil }

	name, value, found := strings.Cut(s, "=")
	if !found { return "", "", false, errors.New("expected: name = value") }

	name = strings.TrimLeft(strings.TrimSpace(name), "-")
	value = strings.TrimSpace(value)
	if len(value) > 1 && value[0] == '"' && value[len(value)-1] == '"' { value = value[1:len(value)-1] }
	return name, value, true, nil
}

// loadConfig applies the config file to all flags not given on the command line (explicit: which are; updated);
// a missing file is an error only if it was asked for (-c)
func loadConfig(fp string, explicit map[string]bool) error {
	if fp == "" { return nil }

	f, err := os.Open(fp)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !explicit["c"] { return nil }
		return err
	}
	defer f.Close()

	given := map[string]bool{}
	for k := range explicit { given[k] = true }

	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		name, value, ok, err := configLine(sc.Text())
		if err != nil { return fmt.Errorf("%s:%d: %w", fp, n, err) }
		if !ok { continue }

		if name == "password" {
			if cfg.pass, err = parsePassHash(value); err != nil { return fmt.Errorf("%s:%d: %w", fp, n, err) }
			continue
		}
		if name == "path" {
			cfg.path = value
			continue
		}
		if configSkip[name] || flag.Lookup(name) == nil {
			return fmt.Errorf("%s:%d: unknown option: %s", fp, n, name)
		}
		if given[name] { continue }
		if err := flag.Set(name, value); err != nil {
			return fmt.Errorf("%s:%d: %s: %w", fp, n, name, err)
		}
		explicit[name] = true
	}
	return sc.Err()
}

// updateConfig sets (or removes, if nil) options in the config file; other lines are kept
func updateConfig(fp string, opts map[string]*string) error {
	b, err := os.ReadFile(fp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) { return err }

	eol := "\n"
	if strings.Contains(string(b), "\r\n") { eol = "\r\n" }

	line := func(name string) string {
		v := *opts[name]
		// quotes and outer spaces are stripped on reading
		if v != strings.TrimSpace(v) || strings.HasPrefix(v, `"`) { v = `"` + v + `"` }
		return strings.TrimSpace(name + " = " + v)
	}

	var lines []string
	done := map[string]bool{}
	if s := strings.TrimRight(string(b), "\r\n"); s != "" {
		for l := range strings.SplitSeq(s, "\n") {
			l = strings.TrimSuffix(l, "\r")
			if name, _, ok, _ := configLine(l); ok {
				if v, found := opts[name]; found {
					if v == nil || done[name] { continue }
					l = line(name)
					done[name] = true
				}
			}
			lines = append(lines, l)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(opts)) {
		if opts[name] != nil && !done[name] { lines = append(lines, line(name)) }
	}

	out := strings.Join(lines, eol)
	if out != "" { out += eol }

	if err := os.MkdirAll(filepath.Dir(fp), 0700); err != nil { return err }
	if err := os.WriteFile(fp, []byte(out), 0600); err != nil { return err }
	return os.Chmod(fp, 0600) // existing file
}

// saveDefaults saves the given flags and folder (if any) as defaults (-save);
// a flag set to its built-in default is removed from the config file
func saveDefaults(fp string, names []string, dir string) error {
	if fp == "" { return errors.New("no config directory, provide a config file (-c)") }

	opts := map[string]*string{}
	for _, name := range names {
		if configSkip[name] { continue }
		f := flag.Lookup(name)
		opts[name] = nil
		if v := f.Value.String(); v != f.DefValue { opts[name] = &v }
	}
	if dir != "" {
		if _, err := os.Stat(dir); err != nil { return err }
		opts["path"] = &dir
	}
	if len(opts) == 0 { return errors.New("nothing to save, add options and / or a folder") }
	for name, v := range opts {
		if v != nil && strings.ContainsAny(*v, "\r\n") { return fmt.Errorf("%s: line breaks aren't supported", name) }
	}
	if err := updateConfig(fp, opts); err != nil { return err }

	fmt.Println("Saved as default:", fp)
	for _, name := range slices.Sorted(maps.Keys(opts)) {
		if v := opts[name]; v != nil {
			fmt.Printf("\t%s = %s\n", name, *v)
		} else {
			fmt.Printf("\t%s: reset to %s\n", name, flag.Lookup(name).DefValue)
		}
	}
	return nil
}

// splitList splits a comma separated list, without blanks and duplicates
func splitList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for v := range strings.SplitSeq(s, ",") {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] { continue }
		seen[v] = true
		out = append(out, v)
	}
	return out
}
