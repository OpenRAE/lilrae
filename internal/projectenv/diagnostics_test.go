package projectenv

import (
	"io"
	"slices"
	"testing"

	"github.com/sirupsen/logrus"
)

type warningHistory struct {
	messages []string
}

func (*warningHistory) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.ErrorLevel}
}

func (h *warningHistory) Fire(entry *logrus.Entry) error {
	h.messages = append(h.messages, entry.Message)
	return nil
}

func TestResolverConstructionLeavesProcessHooksAlone(t *testing.T) {
	logger := logrus.StandardLogger()
	history := new(warningHistory)
	hooks := make(logrus.LevelHooks)
	hooks.Add(history)
	previous := logger.ReplaceHooks(hooks)
	output := logger.Out
	logger.SetOutput(io.Discard)
	t.Cleanup(func() {
		logger.ReplaceHooks(previous)
		logger.SetOutput(output)
	})
	const warning = `The "synthetic" variable is not set. Defaulting to a blank string.`
	var parser Parser
	parser.Resolver(nil, nil)
	logger.Warn(warning)
	if !slices.Equal(history.messages, []string{warning}) {
		t.Fatal("a resolver changed the process logging hooks")
	}
}

func TestComposeFilterRunsBeforeExistingWarningHooks(t *testing.T) {
	t.Parallel()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	history := new(warningHistory)
	hooks := make(logrus.LevelHooks)
	hooks.Add(history)
	logger.ReplaceHooks(guardedHooks(hooks))
	logger.Warn(`The "synthetic" variable is not set. Defaulting to a blank string.`)
	logger.Warn(`The "unrelated" warning must survive.`)
	logger.Warn(`A variable is not set. Defaulting to a blank string.`)
	logger.Error(`An unrelated error.`)
	want := []string{
		"a Compose interpolation input was unavailable",
		`The "unrelated" warning must survive.`,
		`A variable is not set. Defaulting to a blank string.`,
		`An unrelated error.`,
	}
	if !slices.Equal(history.messages, want) {
		t.Fatal("diagnostics did not reach the existing hook with the expected redaction")
	}
}
