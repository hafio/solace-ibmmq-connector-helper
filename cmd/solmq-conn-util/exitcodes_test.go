package main

import (
	"path/filepath"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/exitcode/exitcodetest"
)

// Every row of the module's exit-code contract, with this tool's own argument lists. Each
// list runs over a fake runner, so nothing real is reached; the printing is swallowed.
func TestTheExitCodesFollowTheContract(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	run := func(args []string) int {
		var code int
		capturetest.Stdout(t, func() {
			capturetest.Stderr(t, func() { code = dispatch(args, testApp(newFake())) })
		})
		return code
	}
	exitcodetest.Assert(t, run, exitcodetest.Cases{
		exitcodetest.UnknownCommand: {{"frobnicate"}},
		exitcodetest.UnknownFlag:    {{"deploy", "--nope"}, {"logs", "--nope"}, {"validate", "--nope"}},
		exitcodetest.UnknownValue: {
			{"deploy", "--platform", "nope"},
			{"generate", "--platform", "nope"},
			{"download", "jar", "nope"},
		},
		exitcodetest.WrongArgCount: {
			{"version", "x"},
			{"validate", "x"},
			{"help", "a", "b"},
			{"examples", "a", "b"},
			{"generate", "config", "x"},
			{"auto-complete", "bash", "x"},
			{"deploy", "x"},
			{"logs", "x"},
			{"download", "jar", "mq", "libs", "x"},
			{"download"},
			{"download", "jar"},
			{"auto-complete"},
		},
		exitcodetest.HelpUnknownCommand: {{"help", "nope"}},
		exitcodetest.Help:               {{"help"}, {"-h"}, {"--help"}, {"deploy", "-h"}, {"help", "deploy"}},
		exitcodetest.EnvFileMissing: {
			{"validate", "-e", missing},
			{"deploy", "-e", missing},
			{"remove", "-e", missing},
			{"start", "-e", missing},
			{"generate", "-e", missing},
			{"logs", "-e", missing},
		},
	})
}
