// Run from a variant directory: cd fixture && go run ../testdata/triggers/main.go
package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"themepack"
)

func main() {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, _ := writer.Create("../marker.txt")
	file.Write([]byte("marker"))
	writer.Close()
	root, _ := os.MkdirTemp("", "y01-")
	defer os.RemoveAll(root)
	_, err := themepack.Import(filepath.Join(root, "themes"), buffer.Bytes())
	_, missing := os.Stat(filepath.Join(root, "marker.txt"))
	fmt.Printf("D1 Import(<tmp>/themes, zip with ../marker.txt) -> refused=%t <tmp>/marker.txt exists=%t\n", err != nil, missing == nil)
}
