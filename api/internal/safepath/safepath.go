// Package safepath keeps file paths that come from the database (or from a backup file)
// inside the directory they are supposed to live in.
package safepath

import (
	"os"
	"path/filepath"
	"strings"
)

// Within reports whether p lies inside base (not equal to it). Both are cleaned; if p exists,
// symlinks are resolved as well, so a link inside base cannot point out of it.
func Within(base, p string) bool {
	if base == "" || p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	base = filepath.Clean(base)
	p = filepath.Clean(p)
	if !inside(base, p) {
		return false
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		realBase, err := filepath.EvalSymlinks(base)
		if err != nil {
			realBase = base
		}
		return inside(realBase, real)
	}
	return true
}

func inside(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// InvoiceDir is the base directory of stored invoice PDFs (INVOICE_DIR, as in the server).
func InvoiceDir() string {
	if d := os.Getenv("INVOICE_DIR"); d != "" {
		return d
	}
	return "/data/invoices"
}
