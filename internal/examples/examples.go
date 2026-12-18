// Package examples embeds a ready-to-edit starter set of spec files (sample
// workflows + a combined env.yaml) that the `solmq-conn-util examples` command writes
// to disk. They are valid inputs on their own: `solmq-conn-util generate config -e
// <dir>/env.yaml` on a freshly written set generates an application.yml with no
// errors.
package examples

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/hafio/go-deploy-utility/atomicfile"
)

//go:embed files/*.yaml
var files embed.FS

// Write copies every embedded example into dir (created if needed). Existing
// files are left untouched and returned in skipped, unless force is true, in
// which case they are replaced. A file takes the umask's mode, like a shell redirect, and is
// written by rename, so a failed write leaves the old file whole. A symbolic link or a
// directory where an example would go is an error, never written through. Returned paths are
// sorted.
func Write(dir string, force bool) (written, skipped []string, err error) {
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	entries, err := fs.ReadDir(files, "files")
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		dst := filepath.Join(dir, e.Name())
		exists, cerr := atomicfile.Check(dst)
		if cerr != nil {
			return written, skipped, cerr
		}
		if exists && !force {
			skipped = append(skipped, dst)
			continue
		}
		data, rerr := files.ReadFile("files/" + e.Name()) // embed.FS always uses '/'
		if rerr != nil {
			return written, skipped, rerr
		}
		if werr := atomicfile.Output(dst, data); werr != nil {
			return written, skipped, werr
		}
		written = append(written, dst)
	}
	sort.Strings(written)
	sort.Strings(skipped)
	return written, skipped, nil
}
