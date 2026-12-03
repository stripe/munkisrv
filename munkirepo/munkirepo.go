package munkirepo

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
)

//go:embed catalogs
//go:embed client_resources
//go:embed icons/*
//go:embed manifests
var Repo embed.FS

// ETags returns a strong ETag for every file in fsys, keyed by its slash-separated
// path relative to the root (for example "catalogs/all"). Values are quoted, ready
// to set as an ETag header.
//
// Files in an embed.FS have no modification time, so without an ETag http.FileServer
// cannot answer conditional requests and the Munki client re-downloads catalogs,
// manifests and icons on every run.
// https://github.com/munki/munki/blob/46b81f061ce4b3888ca87eae7daf3d8bc49d0742/code/client/munkilib/gurl.py#L302-L304
func ETags(fsys fs.FS) (map[string]string, error) {
	etags := make(map[string]string)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()

		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		etags[p] = `"` + hex.EncodeToString(h.Sum(nil)) + `"`
		return nil
	})
	if err != nil {
		return nil, err
	}
	return etags, nil
}
