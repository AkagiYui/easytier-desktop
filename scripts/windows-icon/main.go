// Command windows-icon packs the desktop's native mark into a multi-resolution
// Windows icon. PNG entries use a zero width/height byte for the 256px image.
package main

import (
	"bytes"
	"encoding/binary"
	"os"

	desktop "easytier.desktop/ui"
)

func main() {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	var directory, images bytes.Buffer
	write := func(v any) {
		if err := binary.Write(&directory, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	write([3]uint16{0, 1, uint16(len(sizes))})
	for _, size := range sizes {
		img, err := desktop.AppIcon(size)
		if err != nil {
			panic(err)
		}
		write([4]byte{byte(size), byte(size), 0, 0})
		write([2]uint16{1, 32})
		write([2]uint32{uint32(len(img)), uint32(6 + 16*len(sizes) + images.Len())})
		images.Write(img)
	}
	directory.Write(images.Bytes())
	if err := os.WriteFile(os.Args[1], directory.Bytes(), 0600); err != nil {
		panic(err)
	}
}
