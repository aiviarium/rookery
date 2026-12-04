package tui

import (
	"fmt"
	"strings"
)

// Stable ids: each node takes the id of the most similar unused node of
// the previous tree with the same role, or a new one.

func iou(a, b Rect) float64 {
	i, ok := a.Intersect(b)
	if !ok {
		return 0
	}
	ia := float64(i.Rows * i.Cols)
	ua := float64(a.Rows*a.Cols+b.Rows*b.Cols) - ia
	if ua <= 0 {
		return 0
	}
	return ia / ua
}

type prevNode struct {
	n      *Node
	parent string
}

func similarity(p prevNode, n *Node, parent string) (float64, bool) {
	sharedTag := false
	for _, t := range n.Tags {
		if p.n.HasTag(t) {
			sharedTag = true
		}
	}
	overlap := iou(p.n.Bounds, n.Bounds)
	sameLabel := n.Label != "" && n.Label == p.n.Label
	sameLine := n.FirstLine() != "" && strings.TrimSpace(n.FirstLine()) != "" && n.FirstLine() == p.n.FirstLine()
	sameKey := n.Key != "" && n.Key == p.n.Key
	sameParent := p.parent == parent
	if !(sharedTag || overlap > 0.2 || sameLabel || sameLine || (sameKey && sameParent)) {
		return 0, false
	}
	s := 40 * overlap
	for _, add := range []struct {
		on bool
		v  float64
	}{{sharedTag, 100}, {sameParent, 15}, {sameLabel, 25}, {sameLine, 25}, {sameKey, 10}, {p.n.Bounds.Row == n.Bounds.Row, 5}} {
		if add.on {
			s += add.v
		}
	}
	return s, s >= 20
}

// assignIDs gives every node an id: the best match's id in the previous
// tree, or a new <role>-<n> from counter. The root is always screen.
func assignIDs(previous, tree *Tree, counter *uint64) {
	var prev []prevNode
	if previous != nil {
		var flat func(n *Node, parent string)
		flat = func(n *Node, parent string) {
			prev = append(prev, prevNode{n, parent})
			for _, c := range n.Children {
				flat(c, n.ID)
			}
		}
		flat(previous.Root, "")
	}
	used := map[string]bool{}
	var walk func(n *Node, parent string, root bool)
	walk = func(n *Node, parent string, root bool) {
		if root {
			n.ID = "screen"
		} else {
			best, bestScore := "", 0.0
			for _, p := range prev {
				if p.n.Role != n.Role || used[p.n.ID] {
					continue
				}
				if s, ok := similarity(p, n, parent); ok && s >= bestScore {
					best, bestScore = p.n.ID, s
				}
			}
			if best == "" {
				*counter++
				best = fmt.Sprintf("%s-%d", n.Role, *counter)
			}
			n.ID = best
		}
		used[n.ID] = true
		for _, c := range n.Children {
			walk(c, n.ID, false)
		}
	}
	walk(tree.Root, "", true)
}
