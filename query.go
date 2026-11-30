package storm

import (
	"fmt"
	"reflect"

	"github.com/clakeboy/golib/utils"
	"github.com/clakeboy/storm-rev/v2/internal"
	"github.com/clakeboy/storm-rev/v2/q"
	bolt "go.etcd.io/bbolt"
)

// Select a list of records that match a list of matchers.
func (n *node) Select(matchers ...q.Matcher) Query {
	tree := q.And(matchers...)
	return newQuery(n, tree)
}

// Query is the low level query engine used by Storm. It allows to operate searches through an entire bucket.
type Query interface {
	// Skip matching records by the given number
	Skip(int) Query

	// Limit the results by the given number
	Limit(int) Query

	// Order by the given fields, in descending precedence, left-to-right.
	OrderBy(...string) Query

	// Reverse the order of the results
	Reverse() Query

	// Bucket specifies the bucket name
	Bucket(string) Query

	// Find a list of matching records
	Find(any) error

	// First gets the first matching record
	First(any) error

	// Delete all matching records
	Delete(any) error

	// Count all the matching records
	Count(any) (int, error)

	// Returns all the records without decoding them
	Raw() ([][]byte, error)

	// Execute the given function for each raw element
	RawEach(func([]byte, []byte) error) error

	// Execute the given function for each element
	Each(any, func(any) error) error
}

func newQuery(n *node, tree q.Matcher) *query {
	return &query{
		skip:  0,
		limit: -1,
		node:  n,
		tree:  tree,
	}
}

type query struct {
	limit   int
	skip    int
	reverse bool
	tree    q.Matcher
	node    *node
	bucket  string
	orderBy []string
}

func (q *query) Skip(nb int) Query {
	q.skip = nb
	return q
}

func (q *query) Limit(nb int) Query {
	q.limit = nb
	return q
}

func (q *query) OrderBy(field ...string) Query {
	q.orderBy = field
	return q
}

func (q *query) Reverse() Query {
	q.reverse = true
	return q
}

func (q *query) Bucket(bucketName string) Query {
	q.bucket = bucketName
	return q
}

func (q *query) Find(to any) error {
	sink, err := newListSink(q.node, to)
	if err != nil {
		return err
	}

	return q.runQuery(sink)
}

func (q *query) First(to any) error {
	sink, err := newFirstSink(q.node, to)
	if err != nil {
		return err
	}

	q.limit = 1
	return q.runQuery(sink)
}

func (q *query) Delete(kind any) error {
	sink, err := newDeleteSink(q.node, kind)
	if err != nil {
		return err
	}

	if q.node.tx != nil {
		return q.runQuery(sink)
	}

	q.node.s.indexCommitMu.Lock()
	var job *durableIndexJob
	err = q.node.s.Bolt.Update(func(tx *bolt.Tx) error {
		if err := q.query(tx, sink); err != nil {
			return err
		}
		var err error
		job, err = persistDurableIndexJob(tx, q.node.rootBucket, nil, sink.records, nil)
		return err
	})
	if err != nil {
		q.node.s.indexCommitMu.Unlock()
		return err
	}
	return q.node.submitCommittedDurableIndexJob(job)
}

func (q *query) Count(kind any) (int, error) {
	sink, err := newCountSink(q.node, kind)
	if err != nil {
		return 0, err
	}

	err = q.runQuery(sink)
	if err != nil {
		return 0, err
	}

	return sink.counter, nil
}

func (q *query) Raw() ([][]byte, error) {
	sink := newRawSink()

	err := q.runQuery(sink)
	if err != nil {
		return nil, err
	}

	return sink.results, nil
}

func (q *query) RawEach(fn func([]byte, []byte) error) error {
	sink := newRawSink()

	sink.execFn = fn

	return q.runQuery(sink)
}

func (q *query) Each(kind any, fn func(any) error) error {
	sink, err := newEachSink(q.node, kind)
	if err != nil {
		return err
	}

	sink.execFn = fn

	return q.runQuery(sink)
}

func (q *query) runQuery(sink sink) error {
	if q.node.tx != nil {
		return q.query(q.node.tx, sink)
	}
	if sink.readOnly() {
		return q.node.s.Bolt.View(func(tx *bolt.Tx) error {
			return q.query(tx, sink)
		})
	}
	return q.node.s.Bolt.Update(func(tx *bolt.Tx) error {
		return q.query(tx, sink)
	})
}

func (qr *query) query(tx *bolt.Tx, sink sink) error {
	bucketName := qr.bucket
	if bucketName == "" {
		bucketName = sink.bucketName()
	}
	bucket := qr.node.GetBucket(tx, bucketName)

	if qr.limit == 0 {
		return sink.flush()
	}

	var plan *selectIndexPlan

	// Plan indexes against struct field names before matchers are rewritten for raw JSON filtering.
	if rs, ok := sink.(reflectSink); ok && qr.tree != nil {
		vs := rs.elem()
		sc, err := extract(&vs)
		if err != nil {
			return fmt.Errorf("query struct error: %v", err)
		}
		if bucket != nil && bucketName == sc.Name {
			plan, _ = qr.selectIndexPlan(sc)
		}

		// convert struct field name to json field name
		if seter, ok := qr.tree.(q.MatherEach); ok {
			seter.Foreach(func(m q.MatherSetter) {
				// fmt.Println(m.GetField())
				if fv, ok := sc.Fields[m.GetField()]; ok {
					m.SetField(fv.JsonFieldName)
				}
			})
		}

		if seter, ok := qr.tree.(q.MatherSetter); ok {
			if fv, ok := sc.Fields[seter.GetField()]; ok {
				seter.SetField(fv.JsonFieldName)
			}
		}

		// utils.PrintAny(sc)
	}
	sorter := newSorter(qr.node, sink)
	sorter.orderBy = qr.orderBy
	sorter.reverse = qr.reverse
	sorter.skip = qr.skip
	sorter.limit = qr.limit
	if bucket != nil {
		// Read one ordered page straight from the external index when the query
		// has no matchers and sorts by a single indexed field.
		if used, err := qr.runSortedIndexOrder(bucket, bucketName, sink); err != nil {
			return err
		} else if used {
			return sink.flush()
		}

		var rt *utils.ExecTime
		var idx int64
		c := internal.Cursor{C: bucket.Cursor(), Reverse: qr.reverse}
		if qr.node.debug {
			rt = utils.NewExecTime()
			rt.Start()
		}

		if plan != nil {
			used, scanned, err := qr.runSelectIndexPlan(bucket, sorter, plan)
			if err != nil {
				return err
			}
			if used {
				if qr.node.debug {
					fmt.Println("query time:", rt.End(false), scanned)
				}
				return sorter.flush()
			}
		}

		for k, v := c.First(); k != nil; k, v = c.Next() {
			idx++
			if v == nil {
				continue
			}

			stop, err := sorter.filter(qr.tree, bucket, k, v)

			if err != nil {
				return err
			}
			if stop {
				break
			}
		}
		if qr.node.debug {
			fmt.Println("query time:", rt.End(false), idx)
		}
	}

	return sorter.flush()
}

// runSortedIndexOrder reads one ordered page from the external index when the
// query has no matchers and orders by a single indexed field. Without this the
// sorter has to materialize and sort every matching record in memory.
func (qr *query) runSortedIndexOrder(bucket *bolt.Bucket, bucketName string, sink sink) (bool, error) {
	if bucket == nil || len(qr.orderBy) != 1 || qr.limit <= 0 || qr.node.tx != nil ||
		qr.node.s == nil || qr.node.s.indexer == nil {
		return false, nil
	}
	if !queryMatchesEverything(qr.tree) {
		return false, nil
	}
	rs, ok := sink.(reflectSink)
	if !ok {
		return false, nil
	}

	vs := rs.elem()
	sc, err := extract(&vs)
	if err != nil {
		return false, fmt.Errorf("query struct error: %v", err)
	}
	if sc.Name != bucketName {
		return false, nil
	}
	field, ok := sc.Fields[qr.orderBy[0]]
	if !ok || field.IsID || field.Index == "" || !queryFieldUsesIndexOrder(sc, field) {
		return false, nil
	}

	metaBucket := bucket.Bucket([]byte(metadataBucket))
	if metaBucket == nil {
		return false, nil
	}
	coverage, ok := (&meta{node: qr.node, bucket: metaBucket}).indexCoverage()
	if !ok {
		return false, nil
	}
	ids, ok := qr.node.s.indexer.searchSortedByIndex(sc, field.Name, coverage, qr.reverse, qr.limit, qr.skip)
	if !ok {
		return false, nil
	}

	for _, id := range ids {
		raw := bucket.Get(id)
		if raw == nil {
			qr.node.s.indexer.markDirty(sc.Name)
			return false, nil
		}
		if err := sink.add(&item{bucket: bucket, k: id, v: raw}); err != nil {
			return true, err
		}
	}

	return true, nil
}

// queryMatchesEverything reports whether the matcher tree has no leaf
// conditions, so every record matches.
func queryMatchesEverything(tree q.Matcher) bool {
	expr, ok := q.Explain(tree)
	if !ok {
		return false
	}
	return queryExprIsEmpty(expr)
}

func queryExprIsEmpty(expr q.Expr) bool {
	switch expr.Op {
	case q.ExprTrue:
		return true
	case q.ExprAnd:
		for _, child := range expr.Children {
			if !queryExprIsEmpty(child) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// queryFieldUsesIndexOrder keeps the Bleve sort order identical to the sorter's
// value comparison. Struct-like values (notably time.Time) are excluded.
func queryFieldUsesIndexOrder(sc *structConfig, field *fieldConfig) bool {
	if sc.Type == nil {
		return false
	}
	sf, ok := sc.Type.FieldByName(field.Name)
	if !ok {
		return false
	}
	typ := sf.Type
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}
