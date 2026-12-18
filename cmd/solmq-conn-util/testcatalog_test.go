package main

import (
	"testing"

	"github.com/hafio/go-deploy-utility/cataloguetest"
)

// TestTheCatalogueMatchesTheTests is the drift gate for docs/test.md: the module's
// cataloguetest reads every test file under the repository root and holds the catalogue
// to it -- a row per test function, no row for a test that is gone, and the summary
// sentence and the package table equal to the tree. Each finding names the line to fix.
func TestTheCatalogueMatchesTheTests(t *testing.T) {
	cataloguetest.Assert(t, "../..", cataloguetest.Options{})
}
