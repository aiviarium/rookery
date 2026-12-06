package boxdesktop

import (
	"bytes"
	"io"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

func bytesTrim(b []byte) []byte { return bytes.TrimSpace(b) }
