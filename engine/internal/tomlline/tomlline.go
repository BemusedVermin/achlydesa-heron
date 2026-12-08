// Package tomlline reports errors in a TOML data file at the line of the key or table they are about.
package tomlline

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// File is a data file's path and text.
type File struct{ Path, Text string }

// ErrorAt reports an error at the first line that sets or opens k's last part, or at the file if none does.
func (f File) ErrorAt(k toml.Key, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	pattern := regexp.MustCompile(`(^|[\s{,.\[])"?` + regexp.QuoteMeta(k[len(k)-1]) + `"?\s*(=|\])`)
	for i, line := range strings.Split(f.Text, "\n") {
		if pattern.MatchString(line) {
			return fmt.Errorf("%s:%d: %s", f.Path, i+1, msg)
		}
	}
	return fmt.Errorf("%s: %s", f.Path, msg)
}

// ChildError reports an error at the line of template k's i-th [[template.<name>.child]] table, or as ErrorAt does.
func (f File) ChildError(k toml.Key, i int, format string, args ...any) error {
	child := regexp.MustCompile(`^\s*\[\[\s*template\.` + regexp.QuoteMeta(k[1]) + `\.child\s*\]\]`)
	for n, line := range strings.Split(f.Text, "\n") {
		if child.MatchString(line) {
			if i == 0 {
				return fmt.Errorf("%s:%d: %s", f.Path, n+1, fmt.Sprintf(format, args...))
			}
			i--
		}
	}
	return f.ErrorAt(k, format, args...)
}

// TriggerError reports an error at the line of template name's i-th [[template.<name>.trigger]] table, or of the template, without the path.
func (f File) TriggerError(name string, i int, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	q := regexp.QuoteMeta(name)
	trigger := regexp.MustCompile(`^\s*\[\[\s*template\.` + q + `\.trigger\s*\]\]`)
	template := regexp.MustCompile(`^\s*\[\s*template\.` + q + `\s*\]`)
	at := 0
	for n, line := range strings.Split(f.Text, "\n") {
		if at == 0 && template.MatchString(line) {
			at = n + 1
		}
		if trigger.MatchString(line) {
			if i == 0 {
				return fmt.Errorf("line %d: %s", n+1, msg)
			}
			i--
		}
	}
	if at == 0 {
		return errors.New(msg)
	}
	return fmt.Errorf("line %d: %s", at, msg)
}
