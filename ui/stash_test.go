package ui

import (
	"fmt"
	"slices"
	"testing"
)

func TestAddMarkdownsKeepsStableOrder(t *testing.T) {
	m := newStashModel(&commonModel{styles: newStyles(true)})
	a := &markdown{Note: "a.md"}
	b := &markdown{Note: "b.md"}
	alsoB := &markdown{Note: "b.md"}
	c := &markdown{Note: "c.md"}

	for _, md := range []*markdown{b, c, a, alsoB} {
		m.addMarkdowns(md)
	}
	if !slices.Equal(m.markdowns, []*markdown{a, b, alsoB, c}) {
		t.Fatal("expected files in name order, with equal names in discovery order")
	}
}

func TestAddMarkdownsDuringFiltering(t *testing.T) {
	m := newStashModel(&commonModel{styles: newStyles(true)})
	a := &markdown{Note: "a.md"}
	b := &markdown{Note: "b.md"}
	m.markdowns = make([]*markdown, 0, 2)
	m.addMarkdowns(b)
	m.filterState = filtering
	m.filteredMarkdowns = m.markdowns
	m.addMarkdowns(a)
	if !slices.Equal(m.filteredMarkdowns, []*markdown{b}) {
		t.Fatal("new file changed the current filter results")
	}
	m.resetFiltering()
	if !slices.Equal(m.markdowns, []*markdown{a, b}) {
		t.Fatal("expected files in name order after clearing the filter")
	}
}

func BenchmarkAddMarkdowns(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			files := make([]*markdown, n)
			for i := range files {
				files[i] = &markdown{Note: fmt.Sprintf("docs/page-%04d.md", i)}
			}
			common := &commonModel{width: 80, height: 24, styles: newStyles(true)}
			for b.Loop() {
				m := newStashModel(common)
				for _, md := range files {
					m.addMarkdowns(md)
				}
			}
		})
	}
}
