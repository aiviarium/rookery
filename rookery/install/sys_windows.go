package install

import "os"

func owner(os.FileInfo) [2]int { return [2]int{-1, -1} }

func freeBytes(string) (uint64, bool) { return 0, false }
