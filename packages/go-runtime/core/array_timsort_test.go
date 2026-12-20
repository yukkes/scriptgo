package core

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"testing"
)

type oracleCase struct {
	N      int        `json:"n"`
	Mode   string     `json:"mode"`
	Input  []*float64 `json:"input"`
	NCalls int        `json:"nCalls"`
	Trace  string     `json:"trace"`
	Order  string     `json:"order"`
}

type sortItem struct {
	value float64
	id    int
}

func TestSortPinnedNodeComparatorTrace(t *testing.T) {
	file, err := os.Open("testdata/timsort-node-oracles.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := bufio.NewScanner(file)
	count := 0
	for r.Scan() {
		var c oracleCase
		if err := json.Unmarshal(r.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		count++
		t.Run(c.Mode+"/"+strconv.Itoa(c.N), func(t *testing.T) {
			if c.N != len(c.Input) {
				t.Fatal("bad oracle shape")
			}
			values := make([]sortItem, c.N)
			for i, n := range c.Input {
				x := math.NaN()
				if n != nil {
					x = *n
				}
				values[i] = sortItem{x, i}
			}
			trace := sha256.New()
			calls := 0
			err := sortArraySnapshot(values, func(a, b sortItem) (bool, *Thrown) {
				fmt.Fprintf(trace, "%d:%d\n", a.id, b.id)
				calls++
				if c.Mode == "inconsistent" {
					v := (int(a.value) + 7*int(b.value)) % 5
					return v < 2, nil
				}
				return a.value-b.value < 0, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			order := sha256.New()
			for _, v := range values {
				fmt.Fprintln(order, v.id)
			}
			if desc := fmt.Sprintf("%x", order.Sum(nil)); desc != c.Order {
				t.Errorf("permutation mismatch %s want %s", desc, c.Order)
			}
			if got := fmt.Sprintf("%x", trace.Sum(nil)); got != c.Trace || calls != c.NCalls {
				t.Errorf("comparator trace mismatch %s (%d calls), want %s (%d calls)", got, calls, c.Trace, c.NCalls)
			}
		})
	}
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 13 {
		t.Fatalf("wrong oracle count %d", count)
	}
}

func TestAbortsFirstComparatorFailure(t *testing.T) {
	source := []int{7, 3, 9, 5, 1}
	work := append([]int(nil), source...)
	expect := ThrowNumber(7)
	calls := 0
	actual := sortArraySnapshot(work, func(a, b int) (bool, *Thrown) {
		calls++
		if calls == 2 {
			return false, expect
		}
		return a < b, nil
	})
	if actual != expect || calls != 2 || source[0] != 7 || source[1] != 3 {
		t.Fatal("sort continued after a throw or changed the original")
	}
}
