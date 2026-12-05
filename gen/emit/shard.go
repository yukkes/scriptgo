package emit

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// ExpandShards expands any workspace package with Shards > 1 into up to Shards
// synthetic workspace packages in strict topological order (guaranteed free of
// Go import cycles via Tarjan SCC contraction). Earlier shards are emitted as
// library packages (<outDir>_s0, _s1, ...); the final shard keeps the original
// OutDir, GoPackage, Name, and Entry so downstream build commands stay unchanged.
//
// When no package sets Shards > 1, cfg is returned unchanged.
func ExpandShards(program *compiler.Program, c *checker.Checker, cfg *Config) *Config {
	if cfg == nil {
		return nil
	}
	anySharded := false
	for _, w := range cfg.Workspace {
		if w.Shards > 1 {
			anySharded = true
			break
		}
	}
	if !anySharded {
		return cfg
	}

	// Precompute source dirs of all original workspace packages and mark heavy
	// earlier packages (>= 50 TS files, plus packages depending on them) so a
	// sharded package can place files independent of heavy earlier packages in
	// shard 0 to compile in parallel with them.
	nOrig := len(cfg.Workspace)
	origDirs := make([]string, nOrig)
	origFiles := make([][]*ast.SourceFile, nOrig)
	for i, w := range cfg.Workspace {
		origDirs[i] = absPkgDir(cfg, w.Dir)
	}
	for _, sf := range program.GetSourceFiles() {
		if sf.IsDeclarationFile || program.IsSourceFileDefaultLibrary(sf.Path()) || strings.Contains(sf.FileName(), "/node_modules/") {
			continue
		}
		cleaned := filepath.Clean(sf.FileName())
		for i, dir := range origDirs {
			if strings.HasPrefix(cleaned, dir) {
				origFiles[i] = append(origFiles[i], sf)
				break
			}
		}
	}
	for i := range origFiles {
		sort.Slice(origFiles[i], func(a, b int) bool {
			return origFiles[i][a].FileName() < origFiles[i][b].FileName()
		})
	}

	// Map each source file to its original workspace index for external dep detection.
	fileOrigIdx := map[*ast.SourceFile]int{}
	for i, sfs := range origFiles {
		for _, sf := range sfs {
			fileOrigIdx[sf] = i
		}
	}
	heavyOrig := make([]bool, nOrig)
	for i, sfs := range origFiles {
		if len(sfs) >= 50 {
			heavyOrig[i] = true
		}
	}
	// Propagate heavyOrig forward through inter-package imports (e.g. agent -> ai).
	for i := 0; i < nOrig; i++ {
		if heavyOrig[i] {
			continue
		}
		for _, sf := range origFiles[i] {
			for _, target := range fileImportTargets(c, sf) {
				if j, ok := fileOrigIdx[target]; ok && j < i && heavyOrig[j] {
					heavyOrig[i] = true
					break
				}
			}
			if heavyOrig[i] {
				break
			}
		}
	}

	out := &Config{
		Bindings: cfg.Bindings,
		BaseDir:  cfg.BaseDir,
	}
	for i, w := range cfg.Workspace {
		if w.Shards <= 1 || len(origFiles[i]) < w.Shards*2 {
			out.Workspace = append(out.Workspace, w)
			continue
		}
		shards := shardPackage(c, cfg, w, origFiles[i], fileOrigIdx, heavyOrig, i)
		out.Workspace = append(out.Workspace, shards...)
	}
	return out
}

func absPkgDir(cfg *Config, dir string) string {
	if !filepath.IsAbs(dir) && cfg.BaseDir != "" {
		dir = filepath.Join(cfg.BaseDir, dir)
	}
	return filepath.Clean(dir) + string(filepath.Separator)
}

func absEntryPath(cfg *Config, w WorkspacePkg) string {
	if w.Entry == "" {
		return ""
	}
	if filepath.IsAbs(w.Entry) {
		return filepath.Clean(w.Entry)
	}
	dir := w.Dir
	if !filepath.IsAbs(dir) && cfg.BaseDir != "" {
		dir = filepath.Join(cfg.BaseDir, dir)
	}
	return filepath.Clean(filepath.Join(dir, w.Entry))
}

// fileImportTargets returns all SourceFiles referenced by import/export
// declarations (including type-only) or static-string dynamic import() calls.
func fileImportTargets(c *checker.Checker, sf *ast.SourceFile) []*ast.SourceFile {
	var out []*ast.SourceFile
	seen := map[*ast.SourceFile]bool{}
	addSpec := func(spec *ast.Node) {
		if spec == nil || !ast.IsStringLiteral(spec) {
			return
		}
		sym := c.ResolveExternalModuleName(spec)
		if sym == nil || sym.ValueDeclaration == nil || !ast.IsSourceFile(sym.ValueDeclaration) {
			return
		}
		target := sym.ValueDeclaration.AsSourceFile()
		if target != sf && !seen[target] {
			seen[target] = true
			out = append(out, target)
		}
	}
	for _, s := range sf.Statements.Nodes {
		switch {
		case ast.IsImportDeclaration(s):
			addSpec(s.AsImportDeclaration().ModuleSpecifier)
		case ast.IsExportDeclaration(s):
			addSpec(s.AsExportDeclaration().ModuleSpecifier)
		}
	}
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if ast.IsCallExpression(n) {
			ce := n.AsCallExpression()
			if ce.Expression.Kind == ast.KindImportKeyword && ce.Arguments != nil && len(ce.Arguments.Nodes) > 0 {
				addSpec(ce.Arguments.Nodes[0])
			}
		} else if ast.IsImportTypeNode(n) {
			if arg := n.AsImportTypeNode().Argument; arg != nil && ast.IsLiteralTypeNode(arg) {
				addSpec(arg.AsLiteralTypeNode().Literal)
			}
		}
		n.ForEachChild(walk)
		return false
	}
	sf.ForEachChild(walk)
	return out
}

func shardPackage(
	c *checker.Checker,
	cfg *Config,
	w WorkspacePkg,
	sfs []*ast.SourceFile,
	fileOrigIdx map[*ast.SourceFile]int,
	heavyOrig []bool,
	origIdx int,
) []WorkspacePkg {
	n := len(sfs)
	idxOf := make(map[*ast.SourceFile]int, n)
	weights := make([]int, n)
	for i, sf := range sfs {
		idxOf[sf] = i
		weights[i] = strings.Count(sf.Text(), "\n") + 1
	}

	adj := make([][]int, n)
	needsHeavy := make([]bool, n)
	for i, sf := range sfs {
		for _, target := range fileImportTargets(c, sf) {
			if j, ok := idxOf[target]; ok {
				adj[i] = append(adj[i], j)
			} else if oi, ok := fileOrigIdx[target]; ok && oi < origIdx && heavyOrig[oi] {
				needsHeavy[i] = true
			}
		}
		sort.Ints(adj[i])
	}

	entryIdx := -1
	if ep := absEntryPath(cfg, w); ep != "" {
		for i, sf := range sfs {
			if filepath.Clean(sf.FileName()) == ep {
				entryIdx = i
				break
			}
		}
	}

	shardOf, numShards := partitionDAG(adj, weights, needsHeavy, entryIdx, w.Shards)
	if numShards <= 1 {
		return []WorkspacePkg{w}
	}

	// Verify strict DAG invariant across shards: if file u imports file v,
	// shardOf[v] <= shardOf[u].
	for u, deps := range adj {
		for _, v := range deps {
			if shardOf[v] > shardOf[u] {
				panic(fmt.Sprintf("scriptgo: shard DAG violation: %s (shard %d) imports %s (shard %d)",
					sfs[u].FileName(), shardOf[u], sfs[v].FileName(), shardOf[v]))
			}
		}
	}

	shardFiles := make([]map[*ast.SourceFile]bool, numShards)
	for k := range shardFiles {
		shardFiles[k] = map[*ast.SourceFile]bool{}
	}
	for i, sf := range sfs {
		shardFiles[shardOf[i]][sf] = true
	}

	result := make([]WorkspacePkg, numShards)
	for k := 0; k < numShards-1; k++ {
		suffix := "_s" + strconv.Itoa(k)
		result[k] = WorkspacePkg{
			Dir:       w.Dir,
			GoPackage: w.GoPackage + suffix,
			OutDir:    w.OutDir + suffix,
			Exclude:   w.Exclude,
			Tests:     w.Tests,
			files:     shardFiles[k],
		}
	}
	last := w
	last.Shards = 0
	last.files = shardFiles[numShards-1]
	result[numShards-1] = last
	return result
}

// tarjanSCC returns strongly connected components in reverse topological order
// (every dependency component has a strictly smaller index than its dependents).
func tarjanSCC(adj [][]int) [][]int {
	n := len(adj)
	index := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	var sccs [][]int
	next := 0

	var dfs func(v int)
	dfs = func(v int) {
		index[v] = next
		low[v] = next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if index[w] < 0 {
				dfs(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] == index[v] {
			var comp []int
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			sccs = append(sccs, comp)
		}
	}
	for i := 0; i < n; i++ {
		if index[i] < 0 {
			dfs(i)
		}
	}
	return sccs
}

// partitionDAG assigns each file node to a shard in [0, numShards) such that:
//   - all dependencies satisfy shard[v] <= shard[u] (strict Go package DAG)
//   - entryIdx (if >= 0) lands in the final shard (numShards-1)
//   - files independent of heavy earlier workspace packages land in shard 0
//   - middle SCCs are split into a shared core shard plus independent sibling
//     shards that compile in parallel under `go build`.
func partitionDAG(adj [][]int, weights []int, needsHeavy []bool, entryIdx, targetShards int) ([]int, int) {
	n := len(adj)
	if n == 0 || targetShards <= 1 {
		return make([]int, n), 1
	}

	sccs := tarjanSCC(adj)
	m := len(sccs)
	sccOf := make([]int, n)
	sccWeight := make([]int, m)
	sccHeavy := make([]bool, m)
	for i, comp := range sccs {
		for _, u := range comp {
			sccOf[u] = i
			sccWeight[i] += weights[u]
			if needsHeavy != nil && needsHeavy[u] {
				sccHeavy[i] = true
			}
		}
	}

	// Build deduplicated SCC DAG (deps[i] contains j < i, rdeps[j] contains i > j).
	deps := make([][]int, m)
	rdeps := make([][]int, m)
	for i, comp := range sccs {
		seen := map[int]bool{}
		for _, u := range comp {
			for _, v := range adj[u] {
				j := sccOf[v]
				if j != i && !seen[j] {
					seen[j] = true
					deps[i] = append(deps[i], j)
					rdeps[j] = append(rdeps[j], i)
				}
			}
		}
		sort.Ints(deps[i])
	}
	for i := 0; i < m; i++ {
		if sccHeavy[i] {
			continue
		}
		for _, j := range deps[i] {
			if sccHeavy[j] {
				sccHeavy[i] = true
				break
			}
		}
	}

	// Compute topological depth of each SCC.
	depth := make([]int, m)
	maxDepth := 0
	for i := 0; i < m; i++ {
		for _, j := range deps[i] {
			if depth[j]+1 > depth[i] {
				depth[i] = depth[j] + 1
			}
		}
		if depth[i] > maxDepth {
			maxDepth = depth[i]
		}
	}

	// Identify top shard (entry + any huge near-top SCC + their transitive dependents).
	inTop := make([]bool, m)
	if entryIdx >= 0 {
		inTop[sccOf[entryIdx]] = true
	}
	// If the largest SCC sits in the upper half of the DAG, anchor it in top so
	// the main shard isn't tiny while a single lower shard carries the big cycle.
	biggest := 0
	for i := 1; i < m; i++ {
		if sccWeight[i] > sccWeight[biggest] {
			biggest = i
		}
	}
	if maxDepth > 0 && depth[biggest]*2 >= maxDepth {
		inTop[biggest] = true
	} else if entryIdx < 0 {
		// Library package without entry: place highest-depth SCCs in final shard.
		for i := 0; i < m; i++ {
			if depth[i] == maxDepth {
				inTop[i] = true
			}
		}
	}
	for i := 0; i < m; i++ {
		if inTop[i] {
			continue
		}
		for _, j := range deps[i] {
			if inTop[j] {
				inTop[i] = true
				break
			}
		}
	}

	// Identify early shard 0: SCCs that don't depend on heavy earlier workspace
	// packages and are not in top.
	inEarly := make([]bool, m)
	earlyWeight := 0
	totalWeight := 0
	for i := 0; i < m; i++ {
		totalWeight += sccWeight[i]
		if !sccHeavy[i] && !inTop[i] {
			inEarly[i] = true
			earlyWeight += sccWeight[i]
		}
	}
	// Only keep a dedicated early shard when it is non-trivial (>= 5% of lines)
	// and not everything (<= 85% of lines).
	useEarly := earlyWeight*20 >= totalWeight && earlyWeight*20 <= totalWeight*17
	if !useEarly {
		for i := range inEarly {
			inEarly[i] = false
		}
	}

	// Remaining middle SCCs (neither early nor top).
	inMid := make([]bool, m)
	midCount := 0
	for i := 0; i < m; i++ {
		if !inEarly[i] && !inTop[i] {
			inMid[i] = true
			midCount++
		}
	}

	// Assign SCCs to logical slots:
	//   [0] early (optional)
	//   [coreSlot] shared middle core (SCCs with >= 5 transitive mid-dependents, closed downward)
	//   [sibStart .. sibStart+numSib-1] parallel sibling middle shards (no edges between them)
	//   [topSlot] top / entry shard
	sccShard := make([]int, m)
	nextSlot := 0
	if useEarly {
		for i := 0; i < m; i++ {
			if inEarly[i] {
				sccShard[i] = 0
			}
		}
		nextSlot = 1
	}

	// How many slots are available for middle SCCs?
	midBudget := targetShards - nextSlot - 1
	if midBudget < 1 {
		midBudget = 1
	}

	if midCount > 0 {
		if midBudget == 1 {
			for i := 0; i < m; i++ {
				if inMid[i] {
					sccShard[i] = nextSlot
				}
			}
			nextSlot++
		} else {
			// Transitive reverse-dependent sets within inMid.
			transR := make([]map[int]bool, m)
			for i := m - 1; i >= 0; i-- {
				if !inMid[i] {
					continue
				}
				set := map[int]bool{}
				for _, r := range rdeps[i] {
					if inMid[r] {
						set[r] = true
						for k := range transR[r] {
							set[k] = true
						}
					}
				}
				transR[i] = set
			}
			inCore := make([]bool, m)
			for i := 0; i < m; i++ {
				if inMid[i] && len(transR[i]) >= 5 {
					inCore[i] = true
				}
			}
			// Downward closure of inCore within inMid so core never depends on siblings.
			for i := m - 1; i >= 0; i-- {
				if !inCore[i] {
					continue
				}
				for _, j := range deps[i] {
					if inMid[j] {
						inCore[j] = true
					}
				}
			}
			hasCore := false
			for i := 0; i < m; i++ {
				if inCore[i] {
					sccShard[i] = nextSlot
					hasCore = true
				}
			}
			if hasCore {
				nextSlot++
			}

			// Partition remaining middle SCCs (sibs) into weakly connected components
			// and bin-pack them into parallel sibling shards with zero inter-sibling edges.
			inSib := make([]bool, m)
			for i := 0; i < m; i++ {
				if inMid[i] && !inCore[i] {
					inSib[i] = true
				}
			}
			vis := make([]bool, m)
			type wcc struct {
				nodes  []int
				weight int
			}
			var comps []wcc
			for i := 0; i < m; i++ {
				if !inSib[i] || vis[i] {
					continue
				}
				var nodes []int
				w := 0
				q := []int{i}
				vis[i] = true
				for len(q) > 0 {
					x := q[0]
					q = q[1:]
					nodes = append(nodes, x)
					w += sccWeight[x]
					for _, y := range deps[x] {
						if inSib[y] && !vis[y] {
							vis[y] = true
							q = append(q, y)
						}
					}
					for _, y := range rdeps[x] {
						if inSib[y] && !vis[y] {
							vis[y] = true
							q = append(q, y)
						}
					}
				}
				comps = append(comps, wcc{nodes: nodes, weight: w})
			}

			numSib := targetShards - nextSlot - 1
			if numSib < 1 {
				numSib = 1
			}
			if numSib > len(comps) {
				numSib = len(comps)
			}
			if numSib > 0 {
				sort.Slice(comps, func(a, b int) bool {
					if comps[a].weight != comps[b].weight {
						return comps[a].weight > comps[b].weight
					}
					return comps[a].nodes[0] < comps[b].nodes[0]
				})
				binW := make([]int, numSib)
				for _, comp := range comps {
					best := 0
					for b := 1; b < numSib; b++ {
						if binW[b] < binW[best] {
							best = b
						}
					}
					binW[best] += comp.weight
					for _, node := range comp.nodes {
						sccShard[node] = nextSlot + best
					}
				}
				nextSlot += numSib
			}
		}
	}

	topSlot := nextSlot
	for i := 0; i < m; i++ {
		if inTop[i] {
			sccShard[i] = topSlot
		}
	}

	// Compact slot indices (drop any empty slots while preserving order).
	used := make([]bool, topSlot+1)
	for i := 0; i < m; i++ {
		used[sccShard[i]] = true
	}
	remap := make([]int, topSlot+1)
	numShards := 0
	for s, ok := range used {
		if ok {
			remap[s] = numShards
			numShards++
		}
	}

	fileShard := make([]int, n)
	for i, comp := range sccs {
		sh := remap[sccShard[i]]
		for _, u := range comp {
			fileShard[u] = sh
		}
	}
	return fileShard, numShards
}
