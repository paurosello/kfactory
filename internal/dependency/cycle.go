// Package dependency checks issue dependencies in blueprints and live feature plans.
package dependency

import "slices"

// Cycle returns the first cycle among nodes in traversal order, ignoring external blockers.
func Cycle[T comparable](nodes []T, waits map[T][]T) []T {
	const pending, visiting, visited = 1, 2, 3
	state := make(map[T]int, len(nodes))
	for _, n := range nodes {
		state[n] = pending
	}
	var path, found []T
	var visit func(n T)
	visit = func(n T) {
		state[n] = visiting
		path = append(path, n)
		for _, b := range waits[n] {
			if found != nil {
				break
			}
			switch state[b] {
			case pending:
				visit(b)
			case visiting:
				found = slices.Clone(path[slices.Index(path, b):])
			}
		}
		path = path[:len(path)-1]
		state[n] = visited
	}
	for _, n := range nodes {
		if state[n] == pending && found == nil {
			visit(n)
		}
	}
	return found
}
