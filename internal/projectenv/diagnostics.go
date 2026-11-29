package projectenv

import (
	"strings"

	"github.com/sirupsen/logrus"
)

// Parser is the process owner's configured Compose diagnostic boundary.
type Parser struct {
	ready bool
}

// ConfigureParser installs the complete set of dependency hooks during process
// setup. The process owner calls it before serving requests. It keeps the
// current output and formatter and puts the warning filter ahead of the hooks.
func ConfigureParser(hooks logrus.LevelHooks) Parser {
	logrus.StandardLogger().ReplaceHooks(guardedHooks(hooks))
	return Parser{ready: true}
}

func guardedHooks(hooks logrus.LevelHooks) logrus.LevelHooks {
	configured := make(logrus.LevelHooks)
	configured.Add(composeWarningFilter{})
	for level, handlers := range hooks {
		configured[level] = append(configured[level], handlers...)
	}
	return configured
}

type composeWarningFilter struct{}

func (composeWarningFilter) Levels() []logrus.Level { return []logrus.Level{logrus.WarnLevel} }

func (composeWarningFilter) Fire(entry *logrus.Entry) error {
	const suffix = " variable is not set. Defaulting to a blank string."
	if strings.HasPrefix(entry.Message, `The "`) && strings.HasSuffix(entry.Message, suffix) {
		entry.Message = "a Compose interpolation input was unavailable"
	}
	return nil
}
