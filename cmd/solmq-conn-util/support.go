package main

import "github.com/hafio/go-deploy-utility/notice"

// This file holds the one wording of the support statement: solmq-conn-util is
// supported by Solace Professional Services only. The wording is the shared
// module's (github.com/hafio/go-deploy-utility/notice); this tool supplies only
// its name and kind. Every surface that carries the statement
// takes it from here or is gated against it:
//
//   - docs/commands.md and docs/abbreviation.md emit supportNotice.Lines()
//     verbatim (renderCommandsDoc, renderAbbreviationDoc);
//   - README.md and every doc under docs/ carry the block verbatim under the H1,
//     which TestSupportNoticeInHandWrittenDocs requires (noticetest.AssertDocs
//     finds the files itself);
//   - solmq-conn-util-generator.html carries it as HTML, which
//     TestSupportNoticeInGeneratorPage compares against supportNotice.Plain();
//   - `version` prints notice.VersionBlock under its first line.
//
// Terminal help deliberately does not carry it.

// supportNotice is the support statement as a GitHub [!IMPORTANT] alert.
var supportNotice = mustNotice()

// mustNotice builds the tool's notice. A rejected name or kind is a wiring bug in the
// declaration above, so it panics at start-up rather than printing no notice.
func mustNotice() notice.Notice {
	n, err := notice.New("solmq-conn-util", "tool")
	if err != nil {
		panic("support.go: the support notice declaration is invalid: " + err.Error())
	}
	return n
}
