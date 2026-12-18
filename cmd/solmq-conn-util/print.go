package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hafio/go-deploy-utility/atomicfile"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/output"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
)

// errw and outw are the run's two writers. A nil field reads as the process's own stream, so
// an app (or an actionOpts carrying one) built without them still prints.
func (a *app) errw() io.Writer {
	if a.stderr == nil {
		return os.Stderr
	}
	return a.stderr()
}

func (a *app) outw() io.Writer {
	if a.stdout == nil {
		return os.Stdout
	}
	return a.stdout()
}

// progress is the sink for steps, warnings and the closing line: stderr, read at call time so a
// test that swaps os.Stderr sees every line.
func (a *app) progress() *output.Sink { return output.New(a.errw()) }

// results is the sink for what a command returns (reports, lists, validate rows): stdout.
func (a *app) results() *output.Sink { return output.New(a.outw()) }

// finish prints the closing line of a command that changes something, unless err is already on
// the screen as a summary, and returns the exit code err stands for.
func (a *app) finish(what string, err error) int {
	if !output.Printed(err) {
		a.progress().Result(what, err)
	}
	return exitcode.Code(err)
}

// declined is the answer to a question the operator said no to: nothing changed, exit 0.
func (a *app) declined() int {
	a.progress().Info("cancelled; nothing was changed")
	return exitcode.OK
}

// capture returns a capture whose text also appears on stderr as the client writes it, so a
// command's output is shown as it happens and the capture is kept only for code that reads it.
func (a *app) capture() *capture { return &capture{live: a.errw()} }

// fail ends a command that could not do what it was asked with one closing line,
// "[fail] <what>: <cause>", and returns the cause's exit code: 1 for something that ran and
// failed, or that the live system refused, unless the error was marked with exitcode.Usagef or
// exitcode.AsUsage where it was made, which makes it 2. what is "<command> <platform>" once the
// platform is known and "<command>" before. Several problems joined with errors.Join are one
// line: the first follows the command and each other is a further line.
func (a *app) fail(what string, err error) int { return a.finish(what, err) }

// failUsage is fail for a refusal before acting because of what the tool was given: the exit is
// 2 whatever the error was marked with.
func (a *app) failUsage(what string, err error) int {
	return a.finish(what, exitcode.AsUsage(err))
}

// usageMsg is failUsage for a message the caller words inline.
func (a *app) usageMsg(what, format string, args ...any) int {
	return a.failUsage(what, fmt.Errorf(format, args...))
}

// usagePage is usageMsg followed by the verb's own page on stderr.
func (a *app) usagePage(verb, format string, args ...any) int {
	a.usageMsg(verb, format, args...)
	fmt.Fprint(a.errw(), verbUsage(verb))
	return exitcode.Usage
}

// issueErr is what gen found wrong in what the env file and workflows describe, before anything
// ran, as one error: every problem of the module's check of the shared keys when the first issue
// is one (validate.Run puts them first), otherwise the first issue alone -- the tool's own rules
// stop at the first.
func issueErr(errs []gen.Issue) error {
	if !errs[0].Shared {
		return errors.New(errs[0].String())
	}
	var all []error
	for _, e := range errs {
		if e.Shared {
			all = append(all, errors.New(e.String()))
		}
	}
	return errors.Join(all...)
}

// printWarnings prints each warning as a [warn] row.
func (a *app) printWarnings(warns []gen.Issue) {
	s := a.progress()
	for _, w := range warns {
		s.Warn("%s", w.String())
	}
}

// emit puts a generated artifact on stdout, or in the file out with a closing line for what:
// stdout keeps only the artifact. The file takes the umask's mode and is written beside the
// target and renamed over it, so a failed write leaves the old file whole. An existing file asks
// first, after the rendering, through the prompter every other question uses; noPrompt approves
// and a decline ends as every other decline does.
func (a *app) emit(what, out, content string, noPrompt bool) int {
	if out == "" {
		fmt.Fprint(a.outw(), content)
		return exitcode.OK
	}
	exists, err := atomicfile.Check(out)
	if err != nil {
		return a.finish(what, err)
	}
	if exists {
		ok, cerr := confirmOverwrite(a.prompter, noPrompt, out)
		if cerr != nil {
			return a.finish(what, cerr)
		}
		if !ok {
			return a.declined()
		}
	}
	return a.finish(what, atomicfile.Output(out, []byte(content)))
}
