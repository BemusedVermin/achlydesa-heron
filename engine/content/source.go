package content

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// source is a data file's path and text.
type source struct{ Path, Text string }

// ErrorAt reports an error at the first line that sets or opens k's last part, or at the file if none does.
func (f source) ErrorAt(k toml.Key, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	pattern := regexp.MustCompile(`(^|[\s{,.\[])"?` + regexp.QuoteMeta(k[len(k)-1]) + `"?\s*(=|\])`)
	for i, line := range strings.Split(f.Text, "\n") {
		if pattern.MatchString(line) {
			return fmt.Errorf("%s:%d: %s", f.Path, i+1, msg)
		}
	}
	return fmt.Errorf("%s: %s", f.Path, msg)
}
