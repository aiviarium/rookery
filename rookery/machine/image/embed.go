// Package image holds the machine image's recipe, so a nest can build the
// Docker machine image itself.
package image

import (
	"archive/tar"
	"bytes"
	"embed"
	"time"
)

//go:embed Dockerfile 10-rookery-eth0.network
var recipe embed.FS

// Context is the Docker build context of the machine image: its
// Dockerfile and the network file it copies.
func Context() ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"Dockerfile", "10-rookery-eth0.network"} {
		b, err := recipe.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b)), ModTime: time.Unix(0, 0), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
