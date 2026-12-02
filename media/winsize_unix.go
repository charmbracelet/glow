//go:build !windows

package media

import (
	"golang.org/x/sys/unix"
)

// ioctlCellSize queries TIOCGWINSZ on fd to obtain pixel cell size if the
// terminal reports ws_xpixel / ws_ypixel.
func ioctlCellSize(fd int) (cols, rows, cellW, cellH int) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws == nil {
		return 0, 0, 0, 0
	}
	cols = int(ws.Col)
	rows = int(ws.Row)
	if cols > 0 && rows > 0 && ws.Xpixel > 0 && ws.Ypixel > 0 {
		cw := int(ws.Xpixel) / cols
		ch := int(ws.Ypixel) / rows
		if cw >= 4 && cw <= 48 && ch >= 8 && ch <= 96 {
			cellW = cw
			cellH = ch
		}
	}
	return cols, rows, cellW, cellH
}
