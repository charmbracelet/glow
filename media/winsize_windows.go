//go:build windows

package media

func ioctlCellSize(_ int) (cols, rows, cellW, cellH int) {
	return 0, 0, 0, 0
}
