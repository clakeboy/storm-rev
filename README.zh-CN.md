# Storm-rev

[English README](README.md)

Storm-rev 是 [storm](https://github.com/asdine/storm) 的一个分支，基于 [BoltDB/bbolt](https://github.com/etcd-io/bbolt) 提供类型化 CRUD、键值存储、查询器和索引能力。

当前版本将业务数据保存在 BoltDB 中，并使用 [Bleve](https://github.com/blevesearch/bleve) 在数据库文件同级目录维护外部索引，支持普通索引、唯一索引、复合索引和全文索引。

## 安装

```bash
GO111MODULE=on go get -u github.com/clakeboy/storm-rev
```

## 导入

```go
import storm "github.com/clakeboy/storm-rev"
```

## 打开数据库

```go
db, err := storm.Open("my.db")
if err != nil {
  return err
}
defer db.Close()
```

`Open` 支持传入多个选项，例如自定义 bbolt 参数、Codec、已有 Bolt 连接、批量写入模式等。

## 定义模型

```go
type User struct {
  ID    int    // 主键。没有显式 storm:"id" 时，名为 ID 的字段会作为主键。
  Group string `storm:"index,composite=group_age:1"` // 普通索引，并作为复合索引第一列。
  Email string `storm:"unique"`                      // 唯一索引。
  Name  string                                       // 不建索引。
  Age   int    `storm:"index,composite=group_age:2"` // 普通索引，并作为复合索引第二列。
  Bio   string `storm:"fulltext"`                    // 全文索引。
}
```

支持的 `storm` 标签：

- `id`：主键字段。
- `index`：普通索引，支持 `Find`、`One`、`AllByIndex`、`Range`、`Prefix`。
- `unique`：唯一索引，保存时会检查唯一性。
- `fulltext`：全文索引，通过 `Search` 查询。
- `composite=name:order`：复合索引字段，`order` 必须从 `1` 开始且连续。
- `increment`：整数自增字段，可写成 `increment=100` 指定起始值。
- `inline`：读取嵌入结构体中的标签。

复合索引可以和普通索引共用同一个字段：

```go
type User struct {
  ID    int
  Group string `storm:"index,composite=group_age:1"`
  Age   int    `storm:"index,composite=group_age:2"`
}
```

## 保存数据

```go
user := User{
  ID:    10,
  Group: "staff",
  Email: "john@provider.com",
  Name:  "John",
  Age:   21,
  Bio:   "John works on search features",
}

err := db.Save(&user)
```

`Save` 会创建 bucket，更新索引，检查唯一约束，并把对象写入 BoltDB。

大量导入数据时可以使用 `SaveAll`。它会在一个 BoltDB 写事务里校验并写入整个切片，然后批量更新外部索引。

```go
users := []User{
  {ID: 1, Name: "John"},
  {ID: 2, Name: "Jane"},
}

err := db.SaveAll(users)
```

## 自增字段

```go
type Product struct {
  ID                  int    `storm:"id,increment"`
  Name                string
  IndexedIntegerField uint32 `storm:"index,increment"`
  UniqueIntegerField  int16  `storm:"unique,increment=100"`
}

p := Product{Name: "Vacuum Cleaner"}
err := db.Save(&p)
```

保存后，自增字段会被写回结构体。

## 查询

### 查询单条记录

```go
var user User
err := db.One("Email", "john@provider.com", &user)
```

### 查询多条记录

```go
var users []User
err := db.Find("Group", "staff", &users)
```

### 查询全部记录

```go
var users []User
err := db.All(&users)
```

### 按索引顺序查询全部记录

```go
var users []User
err := db.AllByIndex("Age", &users)
```

### 范围查询

```go
var users []User
err := db.Range("Age", 18, 30, &users)
```

### 前缀查询

```go
var users []User
err := db.Prefix("Name", "Jo", &users)
```

### 复合索引查询

`FindByIndex` 用索引名和完整字段值列表查询。当前复合索引只支持完整等值匹配。

```go
var users []User
err := db.FindByIndex("group_age", []any{"staff", 21}, &users)
```

`Select` 也可以在 `And` 条件中包含复合索引所有字段的等值匹配时使用复合索引：

```go
err = db.Select(q.And(
  q.Eq("Group", "staff"),
  q.Eq("Age", 21),
)).Find(&users)
```

`In` 当前不会展开成多次复合索引查询。下面这种写法如果字段本身有普通索引，可以先走单字段索引，再由完整 matcher 过滤候选记录：

```go
err = db.Select(q.And(
  q.In("Group", []string{"staff", "admin"}),
  q.Eq("Age", 21),
)).Find(&users)
```

如果希望明确使用复合索引，可以把 `In` 展开成多个完整等值分支：

```go
err = db.Select(q.Or(
  q.And(q.Eq("Group", "staff"), q.Eq("Age", 21)),
  q.And(q.Eq("Group", "admin"), q.Eq("Age", 21)),
)).Find(&users)
```

### 全文搜索

`fulltext` 字段使用 Bleve 分词索引，并通过 `Search` 查询。`Find` 仍保持精确匹配语义。

```go
type Article struct {
  ID    int
  Title string `storm:"fulltext"`
}

var articles []Article
err := db.Search("Title", "bleve search", &articles)
```

### Skip、Limit、Reverse

```go
var users []User

err := db.Find("Group", "staff", &users, storm.Skip(10))
err = db.Find("Group", "staff", &users, storm.Limit(10))
err = db.Find("Group", "staff", &users, storm.Reverse())
err = db.Find("Group", "staff", &users, storm.Limit(10), storm.Skip(10), storm.Reverse())

err = db.AllByIndex("Age", &users, storm.Limit(10), storm.Skip(10), storm.Reverse())
err = db.Range("Age", 18, 30, &users, storm.Limit(10), storm.Skip(10), storm.Reverse())
err = db.Search("Title", "bleve", &articles, storm.Limit(10), storm.Skip(10), storm.Reverse())
```

## 更新和删除

```go
// 更新非零值字段。
err := db.Update(&User{ID: 10, Name: "Jack", Age: 45})

// 更新单个字段，支持零值。
err = db.UpdateField(&User{ID: 10}, "Age", 0)

// 删除结构体对应记录。
err = db.DeleteStruct(&User{ID: 10})
```

更新和删除会同步维护外部 Bleve 索引。

## 初始化、删除和重建索引

### 初始化 bucket 和索引

```go
err := db.Init(&User{})
```

### 删除 bucket

```go
err := db.Drop(&User{})
err = db.Drop("User")
```

`Drop` 会删除 Bolt bucket，并清理对应的 Bleve 索引目录。

### 重建索引

```go
err := db.ReIndex(&User{})
```

当结构体标签变更、索引目录丢失或表索引被标记为 dirty 时，可以用 `ReIndex` 同步重建索引。为避免长时间阻塞请求，在事务外调用 `ReIndexAsync`。

```go
done, err := db.ReIndexAsync(nil) // 重建当前节点下的所有表，单表可传 &User{}
if err != nil {
    return err
}
go func() {
    if err := <-done; err != nil {
        log.Printf("索引重建失败 %v", err)
    }
}()
return nil
```

返回的 `err` 表示启动错误。结果通道发送一次重建结果后关闭，成功时发送 `nil`。每个数据库同时只接受一个异步重建任务，重复提交会返回 `ErrReIndexBusy`。请保持数据库打开，`Close()` 会等待任务结束。普通写入的同步设置保持不变。

## 索引文件

Storm-rev 把数据保存在 BoltDB 中，把索引作为可重建的外部 Bleve 索引保存。

如果数据库路径是：

```text
/path/app.db
```

索引根目录是：

```text
/path/app_db_index/
```

每个表一个独立索引目录，例如：

```text
/path/app_db_index/User.bleve
```

BoltDB 始终是事实数据源。Bleve 索引是可重建的派生数据，可以随时从 BoltDB 重新生成。索引文档会保存索引字段的精确匹配 token、用于范围/前缀扫描的类型化值、字段存在标记、全文字段，以及复合索引标记。

涉及索引的写入会在修改记录的同一个 BoltDB 事务中追加一条持久化、全局有序的 outbox 记录。事务提交后，由单个有界协调器把并发任务合并成 Bleve batch。这样 Bleve 工作不会占用 Bolt 写锁，大量并发 `Update` 也不会同时制造无界的 segment；进程异常退出后，下一次打开数据库会继续重放已提交但尚未写入 Bleve 的任务。未修改索引字段的 `Update` 会完全跳过 Bleve。

正常情况下，`storm.Open(path)` 默认同步等待索引落盘。也可以显式使用 `BleveSyncWrites()`。使用 `BleveAsyncWrites()` 时，写入在主记录和索引任务提交后返回。需要等待索引追平时，使用带截止时间的 `FlushBleve(ctx)`。

默认情况下，等待索引确认超过 30 秒后，数据库自动降级。此时写入成功表示主记录和索引任务已提交到 BoltDB，索引字段查询会回退到主库。后台在落盘超时后等待 60 秒重试，追平后恢复同步。可用 `db.BleveHealth()` 查看降级状态、最近错误和进度。30 秒只限制索引确认等待，整个写事务仍可能耗时更长。长期故障时请留意 outbox 占用的磁盘空间。

默认模式会向调用方返回当前批次的普通索引错误，连续失败时尝试重建。显式传入 `BleveFailover(timeout, retry)` 可以调整超时和重试间隔，并允许普通索引错误也自动降级而不向调用方返回该错误。

如果索引命中的记录在 BoltDB 中不存在，系统会将对应表标记为 dirty，后续查询会回退到 Bolt 扫描。未完成的索引任务在重启后按顺序重放，也可以显式调用 `ReIndex` 重建索引。

`ReIndex` 使用 Bolt 只读快照，把数据分批写入临时 Bleve 索引，再原子切换索引目录；重建期间不会长期占用 Bolt 写锁。快照期间提交的索引变更会保留在 outbox 中，并在切换后继续重放。

重建和增量写入默认每批最多 4,096 条，显式传入 `BleveFailover` 时默认每批最多 500 条。映射后的文档累计达到 8 MiB 也会提交当前批次。较大的批次能减少落盘次数，但可能增加峰值内存。可通过 `BleveBatchMaxDocs` 和 `BleveBatchMaxBytes` 调整。大量更新优先使用 `SaveAll`。

默认同步写入会合并已排队的请求，无需额外等待。异步写入默认等待 2 毫秒收集请求。可以用 `BleveBatchDelay` 显式设置正数等待时间。

## 高级查询

可以通过 `Select` 和 `q` 包组合更复杂的条件。

`Select` 会在能安全生成候选计划时使用外部索引，然后仍然用原始 matcher 做最终过滤。它可以使用索引字段和 ID 上的 `Eq`/`StrictEq`、索引字段上的 `In`、写成 `And(Gte(...), Lte(...))` 的闭区间范围、完整复合索引等值匹配，以及每个分支都能使用索引的 `Or`。不支持的 matcher、未索引条件、索引中不存在的零值/nil 值、打开中的事务和 dirty 索引会回退为扫描 Bolt bucket。`OrderBy`、`Skip`、`Limit`、`Reverse`、`Find`、`First`、`Count`、`Each`、`Raw` 和 `Delete` 继续走同一套查询流水线。

```go
import "github.com/clakeboy/storm-rev/q"

var users []User
err := db.Select(
  q.Gte("Age", 18),
  q.Lte("Age", 30),
  q.Eq("Group", "staff"),
).Find(&users)
```

常用 matcher：

```go
q.Eq("Name", "John")
q.StrictEq("Age", 21)
q.Gt("Age", 18)
q.Gte("Age", 18)
q.Lt("Age", 30)
q.Lte("Age", 30)
q.Re("Name", "^J")
q.In("Group", []string{"staff", "admin"})
q.And(q.Gt("Age", 18), q.Eq("Group", "staff"))
q.Or(q.Eq("Group", "staff"), q.Eq("Group", "admin"))
q.Not(q.Eq("Group", "guest"))
```

`Query` 支持分页、排序、删除和逐条处理：

```go
query := db.Select(q.Gte("Age", 18)).Limit(10).Skip(20).OrderBy("Age").Reverse()

err := query.Find(&users)

err = query.Each(new(User), func(record interface{}) error {
  user := record.(*User)
  _ = user
  return nil
})

err = query.Delete(new(User))
```

## SQL 使用

Storm-rev 也提供一个小范围的 SQL 层，用于单表读写。它适合调用方已经在组织 SQL 字符串的场景，同时仍然以 BoltDB 作为事实数据源，并通过 Storm-rev 的保存/删除流程维护索引。

创建 SQL 辅助对象时，可以显式注册模型元数据：

```go
type User struct {
  ID     int    `storm:"id,increment" json:"id"`
  Name   string `storm:"index" json:"name"`
  Age    int    `storm:"index" json:"age"`
  Team   string `storm:"index" json:"team"`
  Active bool   `json:"active"`
}

// 注册 User 表和字段定义。
sqlDB, err := db.SQL(&User{})
if err != nil {
  return err
}
```

表名使用 Storm 的 bucket/model 名称。字段名可以使用 Go 字段名，也可以使用 JSON tag 名称，匹配时不区分大小写。如果表结构元数据已经存在，例如已经执行过 `Init`、`Save` 或 `SaveAll`，也可以通过 `db.SQL()` 从元数据加载表定义。

`SELECT *` 使用 `Find` 或 `First`：

```go
var users []User

// ? 占位符会按顺序绑定后面的参数。
err := sqlDB.Find(
  "SELECT * FROM User WHERE age >= ? AND team IN (?, ?) ORDER BY age DESC LIMIT 10",
  &users,
  18,
  "staff",
  "admin",
)
```

查询部分字段使用 `Project`。目标可以是 `[]map[string]any`，也可以是 DTO 切片：

```go
type UserDTO struct {
  Username string `json:"username"`
  UserAge  int    `json:"user_age"`
}

var rows []UserDTO

// 字段别名会匹配 map key 或 DTO 的 json tag。
err := sqlDB.Project(
  "SELECT name AS username, age AS user_age FROM User WHERE team = ? ORDER BY age ASC",
  &rows,
  "staff",
)
```

`SELECT COUNT(*)` 使用 `Count`：

```go
count, err := sqlDB.Count(
  "SELECT COUNT(*) FROM User WHERE active = ?",
  true,
)
```

`INSERT`、`UPDATE` 和 `DELETE` 使用 `Exec`。写入会走 Storm-rev 的保存/删除路径，因此会维护普通索引、唯一索引和外部 Bleve 索引。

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

出于安全考虑，默认不允许没有 `WHERE` 的 `UPDATE` 和 `DELETE`，否则会返回 `ErrSQLUnsafeWrite`。只有明确需要整表写入时，才使用 `WithAllowFullTableWrite(true)`：

```go
result, err = sqlDB.WithAllowFullTableWrite(true).Exec("DELETE FROM User")
```

当前 SQL 支持范围是有意收窄的：

- 每条语句只支持单表；不支持 join、子查询、`GROUP BY`、`HAVING` 和 `DISTINCT`。
- `WHERE` 支持 `=`、`!=`、`>`、`>=`、`<`、`<=`、`IN`、`NOT IN`、`LIKE`、`NOT LIKE`、`AND`、`OR`、`NOT`、括号、字面量、布尔值、`NULL` 和 `?` 占位符。
- `LIKE` 只作用于字符串字段；`%` 匹配任意长度字符，`_` 匹配单个字符，可选用 `ESCAPE` 指定转义字符使后续字符按字面量匹配。匹配区分大小写。
- `ORDER BY` 支持一个或多个字段，但所有字段必须使用同一个排序方向。
- `SELECT` 支持 `LIMIT` 和 offset。
- `Find` 和 `First` 只接收 `SELECT *`；字段投影使用 `Project`，统计使用 `Count`。
- `INSERT` 必须显式写字段列表，并使用 `VALUES`。
- `UPDATE` 不支持更新 ID 字段，也不支持 `ORDER BY` 或 `LIMIT`。
- `DELETE` 不支持 `ORDER BY` 或 `LIMIT`。

## 事务

```go
tx, err := db.Begin(true)
if err != nil {
  return err
}
defer tx.Rollback()

err = tx.Save(&User{ID: 1, Group: "staff"})
if err != nil {
  return err
}

return tx.Commit()
```

打开事务内的查询会直接读取 BoltDB，并回退到扫描而不是信任外部索引，因此可以看到事务内尚未提交的变更。`Commit` 会把索引变更和业务数据写入同一个 Bolt 事务中的持久化 outbox，提交后再批量同步到 Bleve；显式要求重建的表随后使用只读快照重建。`Rollback` 会同时丢弃 BoltDB 变更和对应的 outbox 操作。

可写事务会先取得索引提交顺序锁，再打开 Bolt 写事务；`Commit`、`Rollback` 和失败的 `Begin(true)` 都会释放该锁。这样普通并发 `Save` 不会一边持有索引锁、一边等待显式事务占用的 Bolt writer，从根源上消除两者的锁顺序死锁。

## 配置选项

### Bleve 写入模式

默认使用同步索引模式：

```go
db, err := storm.Open("my.db")
if err != nil {
  return err
}
```

写 API 成功返回时，对应的索引字段变更已经可供后续查询使用。底层仍然通过持久化 outbox 和 group commit 协调器，将并发写合并为有界 Bleve batch。

异步模式是面向吞吐量的显式选项：

```go
db, err := storm.Open("my.db", storm.BleveAsyncWrites())

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
err = db.FlushBleve(ctx)
```

`FlushBleve` 会等待持久化 outbox 和内存协调器队列都清空。`Close` 也会排空正常任务；仍然失败的任务会保留在 Bolt outbox 中，并在下次 `Open` 时恢复。

### BoltOptions

```go
db, err := storm.Open("my.db", storm.BoltOptions(0600, &bolt.Options{
  Timeout: time.Second,
}))
```

### Codec

默认使用 Sonic 实现的 JSON 编码。可以通过 `storm.Codec` 使用其他编码器：

```go
db, err := storm.Open("my.db", storm.Codec(gob.Codec))
```

内置 Codec：

- JSON：`github.com/clakeboy/storm-rev/codec/json`，默认使用 `json.Sonic`，也可显式使用标准库版本 `json.Codec`
- GOB：`github.com/clakeboy/storm-rev/codec/gob`
- Sereal：`github.com/clakeboy/storm-rev/codec/sereal`
- Protocol Buffers：`github.com/clakeboy/storm-rev/codec/protobuf`
- MessagePack：`github.com/clakeboy/storm-rev/codec/msgpack`

### UseDB

可以把已有的 BoltDB 连接交给 Storm-rev：

```go
bDB, err := bolt.Open("bolt.db", 0600, &bolt.Options{Timeout: 10 * time.Second})
db, err := storm.Open("ignored.db", storm.UseDB(bDB))
```

使用 `UseDB` 时，索引目录会根据传入 BoltDB 的文件名创建，并把文件名里的 `.` 替换成 `_`，例如 `bolt.db` 对应 `bolt_db_index`。

### Batch

```go
db, err := storm.Open("my.db", storm.Batch())
```

## 嵌套 bucket

`From` 可以创建相对某个嵌套 bucket 的节点，并复用同一套 API。

```go
repo := db.From("repo")

err := repo.Save(&Issue{
  ID:     1,
  Title:  "Need more features",
  Author: user.ID,
})

var issues []Issue
err = repo.Find("Author", user.ID, &issues)
```

可以继续链式嵌套：

```go
items := db.From("items")
potions := items.From("consumables").From("medicine").From("potions")
_ = potions
```

## 简单键值存储

Storm-rev 也可以作为简单的 key/value 存储使用。

```go
err := db.Set("sessions", "session-id", &user)

var loaded User
err = db.Get("sessions", "session-id", &loaded)

err = db.Delete("sessions", "session-id")
```

## 直接访问 BoltDB

底层 BoltDB 仍然可以直接访问。

```go
err := db.Bolt.View(func(tx *bolt.Tx) error {
  bucket := tx.Bucket([]byte("User"))
  if bucket == nil {
    return nil
  }
  value := bucket.Get([]byte("some-id"))
  _ = value
  return nil
})
```

也可以把 Bolt 事务传给 Storm-rev 节点：

```go
err := db.Bolt.Update(func(tx *bolt.Tx) error {
  node := db.WithTransaction(tx)
  return node.Save(&user)
})
```

## License

MIT

## Credits

- [Asdine El Hrychy](https://github.com/asdine)
- [Bjørn Erik Pedersen](https://github.com/bep)
