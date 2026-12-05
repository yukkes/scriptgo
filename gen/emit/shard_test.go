package emit

import "testing"

func TestTarjanSCC(t *testing.T) {
	// 0 -> 1 -> 2 -> 1 (cycle {1,2}), 3 -> 0
	adj := [][]int{
		{1},
		{2},
		{1},
		{0},
	}
	sccs := tarjanSCC(adj)
	if len(sccs) != 3 {
		t.Fatalf("len(sccs) = %d, want 3: %v", len(sccs), sccs)
	}
	sccOf := make([]int, len(adj))
	for i, c := range sccs {
		for _, u := range c {
			sccOf[u] = i
		}
	}
	if sccOf[1] != sccOf[2] {
		t.Fatalf("expected nodes 1 and 2 in same SCC, got %v", sccs)
	}
	// Reverse topological order: dependencies have smaller SCC index.
	for u, deps := range adj {
		for _, v := range deps {
			if sccOf[v] > sccOf[u] {
				t.Fatalf("edge %d->%d violated reverse topo order: scc[%d]=%d > scc[%d]=%d",
					u, v, v, sccOf[v], u, sccOf[u])
			}
		}
	}
}

func TestPartitionDAG(t *testing.T) {
	// Graph:
	//   0, 1: early leaves (no heavy dep)
	//   2: core (needsHeavy, depends on 0)
	//   3..8: independent mid branches depending on 2 (6 branches -> triggers core + parallel siblings)
	//   9: entry (depends on 3..8)
	adj := [][]int{
		{},                   // 0
		{},                   // 1
		{0},                  // 2 (core)
		{2},                  // 3
		{2},                  // 4
		{2},                  // 5
		{2},                  // 6
		{2},                  // 7
		{2},                  // 8
		{1, 3, 4, 5, 6, 7, 8}, // 9 (entry)
	}
	weights := []int{500, 500, 1000, 400, 400, 400, 400, 400, 400, 600}
	needsHeavy := []bool{false, false, true, true, true, true, true, true, true, true}

	shards, k := partitionDAG(adj, weights, needsHeavy, 9, 5)
	if k != 5 {
		t.Fatalf("numShards = %d, want 5 (shards=%v)", k, shards)
	}
	// Early leaves in shard 0.
	if shards[0] != 0 || shards[1] != 0 {
		t.Fatalf("expected early nodes 0,1 in shard 0, got %v", shards)
	}
	// Core in shard 1.
	if shards[2] != 1 {
		t.Fatalf("expected core node 2 in shard 1, got %v", shards)
	}
	// Entry in final shard.
	if shards[9] != k-1 {
		t.Fatalf("expected entry node 9 in last shard %d, got %d", k-1, shards[9])
	}
	// Sibling branches spread across shards 2 and 3.
	seenSib := map[int]int{}
	for i := 3; i <= 8; i++ {
		if shards[i] != 2 && shards[i] != 3 {
			t.Fatalf("expected sibling node %d in shard 2 or 3, got %d", i, shards[i])
		}
		seenSib[shards[i]]++
	}
	if seenSib[2] != 3 || seenSib[3] != 3 {
		t.Fatalf("expected balanced sibling split 3/3, got %v", seenSib)
	}
	// Strict DAG invariant across all edges.
	for u, deps := range adj {
		for _, v := range deps {
			if shards[v] > shards[u] {
				t.Fatalf("DAG violation: %d (shard %d) -> %d (shard %d)", u, shards[u], v, shards[v])
			}
		}
	}
}
