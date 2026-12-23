package storm

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/index/scorch"
	bolt "go.etcd.io/bbolt"
)

const guardCallback = "storm-rev-guard"

var errBlevePersistTimeout = errors.New("Scorch 落盘超时")

// init 在启动时注册 Scorch 后台异常日志。
func init() {
	scorch.RegistryAsyncErrorCallbacks[guardCallback] = func(err error, path string) {
		log.Printf("storm: Scorch 后台错误 path=%s err=%v", path, err)
	}
}

// BleveFailover 自定义默认的超时和重试间隔，并允许普通索引错误也降级为主库读写。
func BleveFailover(timeout, retry time.Duration) func(*Options) error {
	return func(o *Options) error {
		if timeout <= 0 || retry <= 0 {
			return errors.New("storm: 索引超时及重试间隔必须为正数")
		}
		o.guardTimeout, o.guardRetry = timeout, retry
		return nil
	}
}

// BleveHealth 描述受保护库的索引进度，序号差不等于文档数。
type BleveHealth struct {
	Enabled, Degraded bool
	MaxFiles          int
	FileWarning       bool
	Desired, Applied  uint64
	LastError         string
	LastSuccess       time.Time
}

type bleveGuard struct {
	sync.Mutex
	status         BleveHealth
	timeout, retry time.Duration
	wake           chan struct{}
	changed        chan struct{}
	path           string
	reportErrors   bool
	failedThrough  uint64
	writeErr       error
}

// BleveHealth 返回索引提交状态快照，不访问可能阻塞的 Bleve 实例。
func (db *DB) BleveHealth() BleveHealth {
	g := db.indexer.guard
	if g == nil {
		return BleveHealth{}
	}
	g.Lock()
	defer g.Unlock()
	return g.status
}

// startGuard 只读取启动时的序号，积压任务按页加载。
func (m *bleveIndexManager) startGuard(o *Options) error {
	g := &bleveGuard{timeout: o.guardTimeout, retry: o.guardRetry, wake: make(chan struct{}, 1), changed: make(chan struct{}), path: m.root}
	if g.timeout == 0 {
		g.timeout, g.retry = 30*time.Second, time.Minute
		g.reportErrors = true
	}
	g.status.Enabled = true
	err := m.db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket([]byte(bleveOutboxBucket)); b != nil {
			g.status.Desired = b.Sequence()
			if k, _ := b.Cursor().First(); k == nil {
				g.status.Applied = b.Sequence()
			} else {
				g.status.Degraded = true
				if len(k) == 8 {
					g.status.Applied = binary.BigEndian.Uint64(k) - 1
				}
			}
		}
		if b := tx.Bucket([]byte(bleveStateBucket)); b != nil {
			return b.ForEach(func(k, v []byte) error {
				state, err := readDurableIndexState(b, string(k))
				if state.Dirty || state.Applied < state.Desired {
					m.dirty[string(k)] = true
				}
				return err
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	m.guard = g
	return nil
}

// pending 在索引追平前保守地使用主库查询。
func (g *bleveGuard) pending() bool {
	g.Lock()
	defer g.Unlock()
	return g.status.Applied < g.status.Desired || g.status.Degraded
}

// submit 只通知唯一的消费协程，队列满时合并通知，任务本身由主库保存。
func (g *bleveGuard) submit(seq uint64) *bleveIndexRequest {
	g.Lock()
	if seq > g.status.Desired {
		g.status.Desired = seq
	}
	g.Unlock()
	select {
	case g.wake <- struct{}{}:
	default:
	}
	return &bleveIndexRequest{guard: g, sequence: seq}
}

// failLocked 唤醒全部等待者，避免同一故障反复消耗超时时间。
func (g *bleveGuard) failLocked(err error) {
	if !g.status.Degraded || g.status.LastError != err.Error() {
		log.Printf("storm: 索引降级 path=%s err=%v", g.path, err)
	}
	g.status.Degraded = true
	g.status.LastError = err.Error()
	close(g.changed)
	g.changed = make(chan struct{})
}

// wait 等待已提交任务的持久化确认，降级时由主库保证读写一致性。
func (g *bleveGuard) wait(seq uint64) error {
	timer := time.NewTimer(g.timeout)
	defer timer.Stop()
	g.Lock()
	defer g.Unlock()
	for g.status.Applied < seq && !g.status.Degraded {
		changed := g.changed
		g.Unlock()
		select {
		case <-changed:
			g.Lock()
		case <-timer.C:
			g.Lock()
			if g.status.Applied < seq && !g.status.Degraded {
				g.failLocked(errors.New("等待索引提交超时"))
			}
		}
	}
	if seq > g.status.Applied && seq <= g.failedThrough {
		return g.writeErr
	}
	return nil
}

// page 按提交顺序读取有限数量的任务，释放读事务后再操作索引。
func (m *bleveIndexManager) page(through uint64) ([]*bleveIndexRequest, error) {
	var requests []*bleveIndexRequest
	err := m.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bleveOutboxBucket))
		if b == nil {
			return nil
		}
		c := b.Cursor()
		count, size := 0, uint64(0)
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var j durableIndexJob
			if err := json.Unmarshal(v, &j); err != nil {
				return err
			}
			if j.Sequence > through {
				break
			}
			saves, deletes, drops, err := durableJobRecords(&j)
			if err != nil {
				return err
			}
			requests = append(requests, newBleveIndexRequest(saves, deletes, drops, []*durableIndexJob{&j}))
			count += len(saves) + len(deletes) + len(drops)
			size += uint64(len(v))
			if count >= m.batchMaxDocs || size >= m.batchMaxBytes || len(requests) >= cap(m.indexRequests) {
				break
			}
		}
		return nil
	})
	return requests, err
}

// replayPage 只有收到落盘确认才删除任务，失败后从同一序号重试。
func (m *bleveIndexManager) replayPage(through uint64, attempts int) (uint64, error) {
	reqs, err := m.page(through)
	if err != nil {
		return 0, err
	}
	if len(reqs) == 0 {
		return through, nil
	}
	if m.requestObserver != nil {
		m.requestObserver(reqs)
	}
	jobs := durableRequests(reqs)
	last := durableJobsMaxSequence(jobs)
	if err = m.applyIndexRequests(reqs); err != nil {
		// 超时由关闭句柄和重放恢复，只有连续的普通错误才需要全量修复。
		if m.guard.reportErrors && attempts >= 3 && !errors.Is(err, errBlevePersistTimeout) &&
			m.repair != nil && durableRequestsRepairable(reqs) {
			if repairErr := m.repair(durableReindexTargets(jobs), last); repairErr == nil {
				return last, nil
			}
		}
		return last, err
	}
	clean, err := ackDurableIndexJobs(m.db, jobs)
	if err != nil {
		return last, err
	}
	for table, ok := range clean {
		if ok {
			m.clearDirty(table)
		}
	}
	return last, nil
}

// checkFiles 检查单个索引目录中的文件数，接近 Scorch 默认暂停阈值时预警。
func (m *bleveIndexManager) checkFiles() {
	dirs, err := os.ReadDir(m.root)
	if err != nil {
		return
	}
	peak := 0
	for _, dir := range dirs {
		if !dir.IsDir() || filepath.Ext(dir.Name()) != bleveIndexSuffix {
			continue
		}
		files, err := os.ReadDir(filepath.Join(m.root, dir.Name(), "store"))
		if err != nil {
			continue
		}
		count := 0
		for _, f := range files {
			if !f.IsDir() {
				count++
			}
		}
		peak = max(peak, count)
	}
	g := m.guard
	g.Lock()
	defer g.Unlock()
	if peak >= 800 && !g.status.FileWarning {
		log.Printf("storm: 索引文件数量预警 path=%s files=%d", m.root, peak)
	}
	g.status.MaxFiles = peak
	g.status.FileWarning = peak >= 800
}

// runGuard 串行处理落盘和维护请求，重试间隔内仍可主动重建索引。
func (m *bleveIndexManager) runGuard() {
	defer m.indexWG.Done()
	g := m.guard
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	m.checkFiles()
	var next <-chan time.Time
	attempts := 0
	for {
		select {
		case <-m.closing:
			return
		case <-ticker.C:
			m.checkFiles()
		case req, ok := <-m.indexRequests:
			if !ok {
				return
			}
			m.processIndexRequests([]*bleveIndexRequest{req})
			if g.pending() {
				next = time.After(0)
			}
		case <-g.wake:
			if next == nil && g.pending() {
				next = time.After(m.batchDelay)
			}
		case <-next:
			next = nil
			g.Lock()
			through := g.status.Desired
			g.Unlock()
			attempts++
			applied, err := m.replayPage(through, attempts)
			g.Lock()
			if err != nil {
				delay := g.retry
				if g.reportErrors && !errors.Is(err, errBlevePersistTimeout) {
					g.failedThrough, g.writeErr = applied, err
					if attempts < 3 {
						delay = 250 * time.Millisecond
					}
				}
				g.failLocked(err)
				next = time.After(delay)
			} else {
				attempts = 0
				g.failedThrough, g.writeErr = 0, nil
				g.status.Applied = applied
				g.status.LastSuccess = time.Now()
				if applied < g.status.Desired {
					next = time.After(0)
				} else if g.status.Degraded {
					log.Printf("storm: 索引已追平 path=%s sequence=%d", g.path, applied)
					g.status.Degraded = false
					g.status.LastError = ""
				}
				close(g.changed)
				g.changed = make(chan struct{})
			}
			g.Unlock()
		}
	}
}

// openIndex 仅在运行时切换为显式落盘回调，避免将异步参数写入索引元数据。
func (m *bleveIndexManager) openIndex(path string) (bleve.Index, error) {
	if m.guard == nil {
		return bleve.Open(path)
	}
	return bleve.OpenUsing(path, map[string]any{"unsafe_batch": true, "asyncErrorCallbackName": guardCallback})
}

// createIndex 首次创建时同步持久化映射，再切换到可取消的落盘等待。
func (m *bleveIndexManager) createIndex(path string, cfg *structConfig) (bleve.Index, error) {
	idx, err := bleve.New(path, buildBleveMapping(cfg))
	if err != nil || m.guard == nil {
		return idx, err
	}
	if err = idx.Close(); err != nil {
		return nil, err
	}
	return m.openIndex(path)
}

// persistBatch 等待 Scorch 真正落盘，超时不确认任务，调用方负责关闭旧句柄。
func (m *bleveIndexManager) persistBatch(idx bleve.Index, b *bleve.Batch) error {
	if m.guard == nil {
		return idx.Batch(b)
	}
	done := make(chan error, 1)
	b.SetPersistedCallback(func(err error) { done <- err })
	if err := idx.Batch(b); err != nil {
		return err
	}
	timer := time.NewTimer(m.guard.timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return fmt.Errorf("%w %v", errBlevePersistTimeout, m.guard.timeout)
	case <-m.closing:
		return bleve.ErrorIndexClosed
	}
}
