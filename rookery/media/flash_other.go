//go:build !linux

package media

import (
	"errors"
	"os"
)

func deviceNumbers(os.FileInfo) (major, minor uint32, err error) {
	return 0, 0, errors.New("writing to a device needs Linux; write the image to a file here, or flash it from a Linux machine")
}

func dropCache(*os.File) {}
