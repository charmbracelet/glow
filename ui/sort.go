package ui

import (
	"cmp"
	"slices"
	"sort"
)

func compareMarkdowns(a, b *markdown) int {
	return cmp.Compare(a.Note, b.Note)
}

func sortMarkdowns(mds []*markdown) {
	slices.SortStableFunc(mds, compareMarkdowns)
}

// File discovery usually yields names in order. Insert out-of-order files
// after any equal names to match the stable sort used when clearing a filter.
func insertMarkdown(mds []*markdown, md *markdown) []*markdown {
	if len(mds) == 0 || compareMarkdowns(mds[len(mds)-1], md) <= 0 {
		return append(mds, md)
	}
	i := sort.Search(len(mds), func(i int) bool {
		return compareMarkdowns(mds[i], md) > 0
	})
	return slices.Insert(mds, i, md)
}
