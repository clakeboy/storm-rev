# Storm-rev

[![Go Reference](https://pkg.go.dev/badge/github.com/clakeboy/storm-rev.svg)](https://pkg.go.dev/github.com/clakeboy/storm-rev)

This project is a fork of [storm](https://github.com/asdine/storm), which is a simple and powerful toolkit for BoltDB.

Chinese documentation: [README.zh-CN.md](README.zh-CN.md).

Storm-rev is a simple and powerful toolkit for [BoltDB](https://github.com/coreos/bbolt). It provides typed CRUD helpers, external [Bleve](https://github.com/blevesearch/bleve) indexes, composite indexes, full-text search, an advanced query system, and much more.

In addition to the examples below, see also the [examples in the GoDoc](https://godoc.org/github.com/asdine/storm#pkg-examples).

_For extended queries and support for [Badger](https://github.com/dgraph-io/badger), see also [Genji](https://github.com/asdine/genji)_

## Table of Contents

- [Storm-rev](#Storm-rev)
  - [Table of Contents](#table-of-contents)
  - [Getting Started](#getting-started)
  - [Import Storm](#import-storm)
  - [Open a database](#open-a-database)
  - [Simple CRUD system](#simple-crud-system)
    - [Declare your structures](#declare-your-structures)
    - [Save your object](#save-your-object)
      - [Auto Increment](#auto-increment)
    - [Simple queries](#simple-queries)
      - [Fetch one object](#fetch-one-object)
      - [Fetch multiple objects](#fetch-multiple-objects)
      - [Fetch all objects](#fetch-all-objects)
      - [Fetch all objects sorted by index](#fetch-all-objects-sorted-by-index)
      - [Fetch a range of objects](#fetch-a-range-of-objects)
      - [Fetch objects by prefix](#fetch-objects-by-prefix)
      - [Fetch objects by composite index](#fetch-objects-by-composite-index)
      - [Full-text search](#full-text-search)
      - [Skip, Limit and Reverse](#skip-limit-and-reverse)
      - [Delete an object](#delete-an-object)
      - [Update an object](#update-an-object)
      - [Initialize buckets and indexes before saving an object](#initialize-buckets-and-indexes-before-saving-an-object)
      - [Drop a bucket](#drop-a-bucket)
      - [Re-index a bucket](#re-index-a-bucket)
      - [Index files](#index-files)
    - [Advanced queries](#advanced-queries)
    - [SQL usage](#sql-usage)
    - [Transactions](#transactions)
    - [Options](#options)
      - [BoltOptions](#boltoptions)
      - [MarshalUnmarshaler](#marshalunmarshaler)
        - [Provided Codecs](#provided-codecs)
      - [Use existing Bolt connection](#use-existing-bolt-connection)
      - [Batch mode](#batch-mode)
  - [Nodes and nested buckets](#nodes-and-nested-buckets)
    - [Node options](#node-options)
  - [Simple Key/Value store](#simple-keyvalue-store)
  - [BoltDB](#boltdb)
  - [License](#license)
  - [Credits](#credits)

## Getting Started

```bash
GO111MODULE=on go get -u github.com/clakeboy/storm-rev
```

## Import Storm

```go
import "github.com/clakeboy/storm-rev"
```

## Open a database

Quick way of opening a database

```go
db, err := storm.Open("my.db")

defer db.Close()
```

`Open` can receive multiple options to customize the way it behaves. See [Options](#options) below

## Simple CRUD system

### Declare your structures

```go
type User struct {
  ID int // primary key
  Group string `storm:"index,composite=group_age:1"` // indexed and used as the first field of a composite index
  Email string `storm:"unique"` // indexed with a unique constraint
  Name string // this field will not be indexed
  Age int `storm:"index,composite=group_age:2"` // indexed and used as the second field of a composite index
  Bio string `storm:"fulltext"` // indexed for full-text search
}
```

The primary key can be of any type as long as it is not a zero value. Storm will search for the tag `id`, if not present Storm will search for a field named `ID`.

```go
type User struct {
  ThePrimaryKey string `storm:"id"`// primary key
  Group string `storm:"index"` // this field will be indexed
  Email string `storm:"unique"` // this field will be indexed with a unique constraint
  Name string // this field will not be indexed
}
```

Storm handles tags in nested structures with the `inline` tag

```go
type Base struct {
  Ident bson.ObjectId `storm:"id"`
}

type User struct {
  Base      `storm:"inline"`
  Group     string `storm:"index"`
  Email     string `storm:"unique"`
  Name      string
  CreatedAt time.Time `storm:"index"`
}
```

Supported index tags:

- `storm:"index"`: single-field exact/range/prefix index.
- `storm:"unique"`: single-field index with a unique constraint.
- `storm:"fulltext"`: full-text index for `Search`.
- `storm:"composite=name:order"`: adds a field to a named composite index. Orders must start at `1` and be continuous.
- `storm:"id"`: primary key. If omitted, a field named `ID` is used.
- `storm:"increment"`: auto-increment integer field.
- `storm:"inline"`: reads tags from an embedded struct.

### Save your object

```go
user := User{
  ID: 10,
  Group: "staff",
  Email: "john@provider.com",
  Name: "John",
  Age: 21,
  CreatedAt: time.Now(),
}

err := db.Save(&user)
// err == nil

user.ID++
err = db.Save(&user)
// err == storm.ErrAlreadyExists
```

That's it.

`Save` creates or updates all the required indexes and buckets, checks the unique constraints and saves the object to the store.

Use `SaveAll` when importing many objects. It validates and writes the whole slice in one BoltDB write transaction, then updates the external indexes in batches.

```go
users := []User{
  {ID: 1, Name: "John"},
  {ID: 2, Name: "Jane"},
}

err := db.SaveAll(users)
```

#### Auto Increment

Storm can auto increment integer values so you don't have to worry about that when saving your objects. Also, the new value is automatically inserted in your field.

```go

type Product struct {
  Pk                  int `storm:"id,increment"` // primary key with auto increment
  Name                string
  IntegerField        uint64 `storm:"increment"`
  IndexedIntegerField uint32 `storm:"index,increment"`
  UniqueIntegerField  int16  `storm:"unique,increment=100"` // the starting value can be set
}

p := Product{Name: "Vaccum Cleaner"}

fmt.Println(p.Pk)
fmt.Println(p.IntegerField)
fmt.Println(p.IndexedIntegerField)
fmt.Println(p.UniqueIntegerField)
// 0
// 0
// 0
// 0

_ = db.Save(&p)

fmt.Println(p.Pk)
fmt.Println(p.IntegerField)
fmt.Println(p.IndexedIntegerField)
fmt.Println(p.UniqueIntegerField)
// 1
// 1
// 1
// 100

```

### Simple queries

Any object can be fetched, indexed or not. Storm uses indexes when available, otherwise it uses the [query system](#advanced-queries).

#### Fetch one object

```go
var user User
err := db.One("Email", "john@provider.com", &user)
// err == nil

err = db.One("Name", "John", &user)
// err == nil

err = db.One("Name", "Jack", &user)
// err == storm.ErrNotFound
```

#### Fetch multiple objects

```go
var users []User
err := db.Find("Group", "staff", &users)
```

#### Fetch all objects

```go
var users []User
err := db.All(&users)
```

#### Fetch all objects sorted by index

```go
var users []User
err := db.AllByIndex("CreatedAt", &users)
```

#### Fetch a range of objects

```go
var users []User
err := db.Range("Age", 10, 21, &users)
```

#### Fetch objects by prefix

```go
var users []User
err := db.Prefix("Name", "Jo", &users)
```

#### Fetch objects by composite index

Composite indexes are declared with `composite=<index name>:<field order>` and queried with `FindByIndex`.
The current composite index API supports full equality matches.

```go
type User struct {
  ID    int
  Group string `storm:"index,composite=group_age:1"`
  Age   int    `storm:"index,composite=group_age:2"`
}

var users []User
err := db.FindByIndex("group_age", []any{"staff", 21}, &users)
```

`Select` can also use a composite index when an `And` matcher contains equality
conditions for every field in the composite index:

```go
err = db.Select(q.And(
  q.Eq("Group", "staff"),
  q.Eq("Age", 21),
)).Find(&users)
```

`In` does not currently expand into composite-index lookups. A query such as
`q.And(q.In("Group", []string{"staff", "admin"}), q.Eq("Age", 21))` can still
use a single-field index when one exists, then the full matcher filters the
candidate records. To force composite-index usage, expand the condition into
`Or` branches where each branch has full equality values:

```go
err = db.Select(q.Or(
  q.And(q.Eq("Group", "staff"), q.Eq("Age", 21)),
  q.And(q.Eq("Group", "admin"), q.Eq("Age", 21)),
)).Find(&users)
```

#### Full-text search

Use `storm:"fulltext"` for fields that should be analyzed by Bleve and queried with `Search`.
This is separate from `Find`, which keeps exact-match semantics.

```go
type Article struct {
  ID    int
  Title string `storm:"fulltext"`
}

var articles []Article
err := db.Search("Title", "bleve search", &articles)
```

#### Skip, Limit and Reverse

```go
var users []User
err := db.Find("Group", "staff", &users, storm.Skip(10))
err = db.Find("Group", "staff", &users, storm.Limit(10))
err = db.Find("Group", "staff", &users, storm.Reverse())
err = db.Find("Group", "staff", &users, storm.Limit(10), storm.Skip(10), storm.Reverse())

err = db.All(&users, storm.Limit(10), storm.Skip(10), storm.Reverse())
err = db.AllByIndex("CreatedAt", &users, storm.Limit(10), storm.Skip(10), storm.Reverse())
err = db.Range("Age", 10, 21, &users, storm.Limit(10), storm.Skip(10), storm.Reverse())
err = db.Search("Title", "bleve", &articles, storm.Limit(10), storm.Skip(10), storm.Reverse())
```

#### Delete an object

```go
err := db.DeleteStruct(&user)
```

#### Update an object

```go
// Update multiple fields
// Only works for non zero-value fields (e.g. Name can not be "", Age can not be 0)
err := db.Update(&User{ID: 10, Name: "Jack", Age: 45})

// Update a single field
// Also works for zero-value fields (0, false, "", ...)
err := db.UpdateField(&User{ID: 10}, "Age", 0)
```

#### Initialize buckets and indexes before saving an object

```go
err := db.Init(&User{})
```

Useful when starting your application

#### Drop a bucket

Using the struct

```go
err := db.Drop(&User)
```

Using the bucket name

```go
err := db.Drop("User")
```

#### Re-index a bucket

```go
err := db.ReIndex(&User{})
```

Useful when the structure has changed, when external index files need to be rebuilt, or after an index was marked dirty because an index update or consistency check failed.
Use `ReIndex` to wait for completion. To keep a request from blocking on a long rebuild, call `ReIndexAsync` outside a transaction.

```go
done, err := db.ReIndexAsync(nil)
if err != nil {
    return err
}
go func() {
    if err := <-done; err != nil {
        log.Printf("Index rebuild failed %v", err)
    }
}()
return nil
```

Pass `nil` for all tables under the current node or `&User{}` for one table. The returned error reports startup failures. The channel delivers one result (`nil` on success) and closes. Each database accepts one asynchronous rebuild at a time and returns `ErrReIndexBusy` for overlapping submissions. Keep the database open because `Close()` waits for the rebuild. Normal write settings are unchanged.

#### Index files

Storm-rev stores records in BoltDB and stores indexes as external Bleve indexes.
If the Bolt database is `/path/app.db`, index files are stored under `/path/app_db_index/`.
Each table gets its own Bleve index directory, for example `/path/app_db_index/User.bleve`.

BoltDB remains the source of truth. Bleve indexes are derived data and can be recreated from BoltDB at any time. The index documents store exact-match tokens, typed values for range/prefix scans, field-existence markers, full-text fields, and composite-index markers for the indexed struct fields.

Indexed writes append a durable, sequence-ordered outbox entry in the same BoltDB transaction as the record change. After that transaction commits, one bounded coordinator combines concurrent work into Bleve batches. This keeps Bleve work outside Bolt's writer lock, prevents concurrent `Update` calls from creating an unbounded segment storm, and lets startup replay any committed index work that was not applied before a crash. Updates that do not change an indexed value skip Bleve entirely.

Under normal conditions, `storm.Open(path)` waits for index persistence. `BleveSyncWrites()` selects this behavior explicitly. With `BleveAsyncWrites()`, writes return after Bolt commits the record and its index job. Use `FlushBleve(ctx)` with a deadline to wait for the index to catch up.

By default, a 30-second wait for index confirmation triggers degraded mode. Successful writes then guarantee that Bolt has committed the record and index job. Indexed reads fall back to Bolt. The worker retries 60 seconds after a persistence timeout and resumes synchronous operation once caught up. Check `db.BleveHealth()` for progress and errors. The timeout applies only to index confirmation. The entire write may take longer. Watch outbox disk usage during prolonged outages.

The default mode reports ordinary index errors for the affected batch and attempts a rebuild after repeated failures. Passing `BleveFailover(timeout, retry)` explicitly customizes the intervals and also allows ordinary index errors to trigger fallback without returning those errors to the caller.

If an index hit points to a missing Bolt record, Storm marks the table index dirty and falls back to Bolt scans. Pending entries replay in sequence after a restart. Callers can also rebuild explicitly.

```go
err := db.ReIndex(&User{})
```

`ReIndex` reads a Bolt snapshot and builds a temporary Bleve index in bounded batches, then atomically switches the index directory. It does not hold Bolt's writer lock during the rebuild. Indexed writes committed while the snapshot is being rebuilt remain in the outbox and are replayed after the switch.

Rebuilds and incremental writes default to 4,096 documents per batch, or 500 with `BleveFailover`. Batches also flush when mapped documents reach 8 MiB. Larger batches reduce disk commits but can raise peak memory use. Tune these limits with `BleveBatchMaxDocs` and `BleveBatchMaxBytes`. Prefer `SaveAll` for bulk updates.

By default, synchronous writes combine requests already in the queue without an extra delay. Asynchronous writes use a 2 ms collection window. Pass a positive `BleveBatchDelay` to set an explicit window.

### Advanced queries

For more complex queries, you can use the `Select` method.
`Select` takes any number of [`Matcher`](https://godoc.org/github.com/asdine/storm/q#Matcher) from the [`q`](https://godoc.org/github.com/asdine/storm/q) package.

`Select` uses external indexes when it can build a safe candidate plan, then still runs the original matcher as the final filter. It can use `Eq`/`StrictEq` on indexed fields and IDs, `In` on indexed fields, closed ranges written as `And(Gte(...), Lte(...))`, complete composite equality matches, and `Or` only when every branch can use an index. Unsupported matchers, unindexed conditions, zero/nil values that are not present in the index, open transactions, and dirty indexes fall back to scanning the Bolt bucket. `OrderBy`, `Skip`, `Limit`, `Reverse`, `Find`, `First`, `Count`, `Each`, `Raw`, and `Delete` continue to use the same query pipeline.

Here are some common Matchers:

```go
// Equality
q.Eq("Name", John)

// Strictly greater than
q.Gt("Age", 7)

// Lesser than or equal to
q.Lte("Age", 77)

// Regex with name that starts with the letter D
q.Re("Name", "^D")

// In the given slice of values
q.In("Group", []string{"Staff", "Admin"})

// Comparing fields
q.EqF("FieldName", "SecondFieldName")
q.LtF("FieldName", "SecondFieldName")
q.GtF("FieldName", "SecondFieldName")
q.LteF("FieldName", "SecondFieldName")
q.GteF("FieldName", "SecondFieldName")
```

Matchers can also be combined with `And`, `Or` and `Not`:

```go

// Match if all match
q.And(
  q.Gt("Age", 7),
  q.Re("Name", "^D")
)

// Match if one matches
q.Or(
  q.Re("Name", "^A"),
  q.Not(
    q.Re("Name", "^B")
  ),
  q.Re("Name", "^C"),
  q.In("Group", []string{"Staff", "Admin"}),
  q.And(
    q.StrictEq("Password", []byte(password)),
    q.Eq("Registered", true)
  )
)
```

You can find the complete list in the [documentation](https://godoc.org/github.com/asdine/storm/q#Matcher).

`Select` takes any number of matchers and wraps them into a `q.And()` so it's not necessary to specify it. It returns a [`Query`](https://godoc.org/github.com/asdine/storm#Query) type.

```go
query := db.Select(q.Gte("Age", 7), q.Lte("Age", 77))
```

The `Query` type contains methods to filter and order the records.

```go
// Limit
query = query.Limit(10)

// Skip
query = query.Skip(20)

// Calls can also be chained
query = query.Limit(10).Skip(20).OrderBy("Age").Reverse()
```

But also to specify how to fetch them.

```go
var users []User
err = query.Find(&users)

var user User
err = query.First(&user)
```

Examples with `Select`:

```go
// Find all users with an ID between 10 and 100
err = db.Select(q.Gte("ID", 10), q.Lte("ID", 100)).Find(&users)

// Nested matchers
err = db.Select(q.Or(
  q.Gt("ID", 50),
  q.Lt("Age", 21),
  q.And(
    q.Eq("Group", "admin"),
    q.Gte("Age", 21),
  ),
)).Find(&users)

query := db.Select(q.Gte("ID", 10), q.Lte("ID", 100)).Limit(10).Skip(5).Reverse().OrderBy("Age", "Name")

// Find multiple records
err = query.Find(&users)
// or
err = db.Select(q.Gte("ID", 10), q.Lte("ID", 100)).Limit(10).Skip(5).Reverse().OrderBy("Age", "Name").Find(&users)

// Find first record
err = query.First(&user)
// or
err = db.Select(q.Gte("ID", 10), q.Lte("ID", 100)).Limit(10).Skip(5).Reverse().OrderBy("Age", "Name").First(&user)

// Delete all matching records
err = query.Delete(new(User))

// Fetching records one by one (useful when the bucket contains a lot of records)
query = db.Select(q.Gte("ID", 10),q.Lte("ID", 100)).OrderBy("Age", "Name")

err = query.Each(new(User), func(record interface{}) error) {
  u := record.(*User)
  ...
  return nil
}
```

See the [documentation](https://godoc.org/github.com/asdine/storm#Query) for a complete list of methods.

### SQL usage

Storm-rev also exposes a small SQL layer for single-table reads and writes. It is useful when callers already build SQL strings, while still keeping BoltDB as the source of truth and keeping Storm-rev indexes in sync.

Register model metadata explicitly when you create the SQL helper:

```go
type User struct {
  ID     int    `storm:"id,increment" json:"id"`
  Name   string `storm:"index" json:"name"`
  Age    int    `storm:"index" json:"age"`
  Team   string `storm:"index" json:"team"`
  Active bool   `json:"active"`
}

// Register the User table and its columns.
sqlDB, err := db.SQL(&User{})
if err != nil {
  return err
}
```

The table name is the Storm bucket/model name. Column names can use either Go field names or JSON tag names, case-insensitively. If schema metadata already exists, for example after `Init`, `Save`, or `SaveAll`, `db.SQL()` can also load table definitions from metadata.

Use `Find` or `First` for `SELECT *` queries:

```go
var users []User

// Placeholders are bound from the variadic args.
err := sqlDB.Find(
  "SELECT * FROM User WHERE age >= ? AND team IN (?, ?) ORDER BY age DESC LIMIT 10",
  &users,
  18,
  "staff",
  "admin",
)
```

Use `Project` for selected columns. The destination can be `[]map[string]any` or a DTO slice:

```go
type UserDTO struct {
  Username string `json:"username"`
  UserAge  int    `json:"user_age"`
}

var rows []UserDTO

// Column aliases are matched against map keys or DTO json tags.
err := sqlDB.Project(
  "SELECT name AS username, age AS user_age FROM User WHERE team = ? ORDER BY age ASC",
  &rows,
  "staff",
)
```

Use `Count` for `SELECT COUNT(*)`:

```go
count, err := sqlDB.Count(
  "SELECT COUNT(*) FROM User WHERE active = ?",
  true,
)
```

Use `Exec` for `INSERT`, `UPDATE`, and `DELETE`. Writes go through Storm-rev's save/delete path, so normal indexes and unique constraints are maintained.

```go
result, err := sqlDB.Exec(
  "INSERT INTO User (name, age, team, active) VALUES (?, ?, ?, ?)",
  "Alice",
  31,
  "staff",
  true,
)
if err != nil {
  return err
}
fmt.Println(result.RowsAffected, result.LastInsertID)

result, err = sqlDB.Exec(
  "UPDATE User SET team = ?, age = ? WHERE name = ?",
  "ops",
  32,
  "Alice",
)

result, err = sqlDB.Exec(
  "DELETE FROM User WHERE active = ?",
  false,
)
```

For safety, `UPDATE` and `DELETE` without `WHERE` return `ErrSQLUnsafeWrite` by default. Use `WithAllowFullTableWrite(true)` only when a whole-table write is intentional:

```go
result, err = sqlDB.WithAllowFullTableWrite(true).Exec("DELETE FROM User")
```

Supported SQL is intentionally limited:

- One table per statement; joins, subqueries, `GROUP BY`, `HAVING`, and `DISTINCT` are not supported.
- `WHERE` supports `=`, `!=`, `>`, `>=`, `<`, `<=`, `IN`, `NOT IN`, `LIKE`, `NOT LIKE`, `AND`, `OR`, `NOT`, parentheses, literals, booleans, `NULL`, and `?` placeholders.
- `LIKE` only works on string columns; `%` matches any sequence, `_` matches one character, and an optional `ESCAPE` character makes the next character literal. Matching is case-sensitive.
- `ORDER BY` supports one or more columns, but all columns must use the same direction.
- `LIMIT`/offset are supported for `SELECT`.
- `Find` and `First` require `SELECT *`; use `Project` for column lists and `Count` for `COUNT(*)`.
- `INSERT` requires an explicit column list and `VALUES`.
- `UPDATE` does not support updating the ID field, `ORDER BY`, or `LIMIT`.
- `DELETE` does not support `ORDER BY` or `LIMIT`.

### Transactions

```go
tx, err := db.Begin(true)
if err != nil {
  return err
}
defer tx.Rollback()

accountA.Amount -= 100
accountB.Amount += 100

err = tx.Save(accountA)
if err != nil {
  return err
}

err = tx.Save(accountB)
if err != nil {
  return err
}

return tx.Commit()
```

Queries inside an open transaction read from BoltDB and fall back to scanning instead of trusting external indexes, so they can see uncommitted changes. On `Commit`, pending index mutations are written to the durable outbox in the same Bolt transaction and applied after commit; tables explicitly marked for reindexing are then rebuilt from a read snapshot. `Rollback` discards both the BoltDB changes and the corresponding outbox work.

Writable transactions acquire the index commit-order gate before opening the Bolt write transaction. `Commit`, `Rollback`, and a failed `Begin(true)` release that gate, preventing an ordinary concurrent `Save` from holding the index gate while waiting for the explicit transaction's Bolt writer.

### Options

Storm options are functions that can be passed when constructing you Storm instance. You can pass it any number of options.

#### Bleve write mode

External-index writes are synchronous by default:

```go
db, err := storm.Open("my.db")
if err != nil {
  return err
}
```

When a mutating API returns successfully, its indexed-field changes are visible to subsequent queries. The durable outbox and group-commit coordinator are still used internally, so concurrent writes are combined into bounded Bleve batches.

Asynchronous mode is an explicit throughput-oriented option:

```go
db, err := storm.Open("my.db", storm.BleveAsyncWrites())

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
err = db.FlushBleve(ctx)
```

`FlushBleve` waits for both the durable outbox and the in-memory coordinator queue to drain. `Close` also drains healthy queued work; work that still fails remains in the Bolt outbox and is recovered on the next `Open`.

#### BoltOptions

By default, Storm opens a database with the mode `0600` and a timeout of one second.
You can change this behavior by using `BoltOptions`

```go
db, err := storm.Open("my.db", storm.BoltOptions(0600, &bolt.Options{Timeout: 1 * time.Second}))
```

#### MarshalUnmarshaler

To store the data in BoltDB, Storm marshals it with Sonic-backed JSON by default. If you wish to change this behavior you can pass a codec that implements [`codec.MarshalUnmarshaler`](https://godoc.org/github.com/asdine/storm/codec#MarshalUnmarshaler) via the [`storm.Codec`](https://godoc.org/github.com/asdine/storm#Codec) option:

```go
db := storm.Open("my.db", storm.Codec(myCodec))
```

##### Provided Codecs

You can easily implement your own `MarshalUnmarshaler`, but Storm comes with built-in support for [JSON](https://godoc.org/github.com/asdine/storm/codec/json) (Sonic-backed by default, with the standard-library codec also available), [GOB](https://godoc.org/github.com/asdine/storm/codec/gob),  [Sereal](https://godoc.org/github.com/asdine/storm/codec/sereal), [Protocol Buffers](https://godoc.org/github.com/asdine/storm/codec/protobuf) and [MessagePack](https://godoc.org/github.com/asdine/storm/codec/msgpack).

These can be used by importing the relevant package and use that codec to configure Storm. The example below shows all variants (without proper error handling):

```go
import (
  "github.com/clakeboy/storm-rev"
  "github.com/clakeboy/storm-rev/codec/gob"
  "github.com/clakeboy/storm-rev/codec/json"
  "github.com/clakeboy/storm-rev/codec/sereal"
  "github.com/clakeboy/storm-rev/codec/protobuf"
  "github.com/clakeboy/storm-rev/codec/msgpack"
)

var gobDb, _ = storm.Open("gob.db", storm.Codec(gob.Codec))
var jsonDb, _ = storm.Open("json.db", storm.Codec(json.Codec))
var serealDb, _ = storm.Open("sereal.db", storm.Codec(sereal.Codec))
var protobufDb, _ = storm.Open("protobuf.db", storm.Codec(protobuf.Codec))
var msgpackDb, _ = storm.Open("msgpack.db", storm.Codec(msgpack.Codec))
```

**Tip**: Adding Storm tags to generated Protobuf files can be tricky. A good solution is to use [this tool](https://github.com/favadi/protoc-go-inject-tag) to inject the tags during the compilation.

#### Use existing Bolt connection

You can use an existing connection and pass it to Storm

```go
bDB, _ := bolt.Open(filepath.Join(dir, "bolt.db"), 0600, &bolt.Options{Timeout: 10 * time.Second})
db := storm.Open("my.db", storm.UseDB(bDB))
```

#### Batch mode

Batch mode can be enabled to speed up concurrent writes (see [Batch read-write transactions](https://github.com/coreos/bbolt#batch-read-write-transactions))

```go
db := storm.Open("my.db", storm.Batch())
```

## Nodes and nested buckets

Storm takes advantage of BoltDB nested buckets feature by using `storm.Node`.
A `storm.Node` is the underlying object used by `storm.DB` to manipulate a bucket.
To create a nested bucket and use the same API as `storm.DB`, you can use the `DB.From` method.

```go
repo := db.From("repo")

err := repo.Save(&Issue{
  Title: "I want more features",
  Author: user.ID,
})

err = repo.Save(newRelease("0.10"))

var issues []Issue
err = repo.Find("Author", user.ID, &issues)

var release Release
err = repo.One("Tag", "0.10", &release)
```

You can also chain the nodes to create a hierarchy

```go
chars := db.From("characters")
heroes := chars.From("heroes")
enemies := chars.From("enemies")

items := db.From("items")
potions := items.From("consumables").From("medicine").From("potions")
```

You can even pass the entire hierarchy as arguments to `From`:

```go
privateNotes := db.From("notes", "private")
workNotes :=  db.From("notes", "work")
```

### Node options

A Node can also be configured. Activating an option on a Node creates a copy, so a Node is always thread-safe.

```go
n := db.From("my-node")
```

Give a bolt.Tx transaction to the Node

```go
n = n.WithTransaction(tx)
```

Enable batch mode

```go
n = n.WithBatch(true)
```

Use a Codec

```go
n = n.WithCodec(gob.Codec)
```

## Simple Key/Value store

Storm can be used as a simple, robust, key/value store that can store anything.
The key and the value can be of any type as long as the key is not a zero value.

Saving data :

```go
db.Set("logs", time.Now(), "I'm eating my breakfast man")
db.Set("sessions", bson.NewObjectId(), &someUser)
db.Set("weird storage", "754-3010", map[string]interface{}{
  "hair": "blonde",
  "likes": []string{"cheese", "star wars"},
})
```

Fetching data :

```go
user := User{}
db.Get("sessions", someObjectId, &user)

var details map[string]interface{}
db.Get("weird storage", "754-3010", &details)

db.Get("sessions", someObjectId, &details)
```

Deleting data :

```go
db.Delete("sessions", someObjectId)
db.Delete("weird storage", "754-3010")
```

You can find other useful methods in the [documentation](https://godoc.org/github.com/asdine/storm#KeyValueStore).

## BoltDB

BoltDB is still easily accessible and can be used as usual

```go
db.Bolt.View(func(tx *bolt.Tx) error {
  bucket := tx.Bucket([]byte("my bucket"))
  val := bucket.Get([]byte("any id"))
  fmt.Println(string(val))
  return nil
})
```

A transaction can be also be passed to Storm

```go
db.Bolt.Update(func(tx *bolt.Tx) error {
  ...
  dbx := db.WithTransaction(tx)
  err = dbx.Save(&user)
  ...
  return nil
})
```

## License

MIT

## Credits

- [Asdine El Hrychy](https://github.com/asdine)
- [Bjørn Erik Pedersen](https://github.com/bep)
