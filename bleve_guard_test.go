package storm

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/index/scorch"
	"github.com/clakeboy/storm-rev/v2/q"
	"github.com/stretchr/testify/require"
)

type wrappedIndex = bleve.Index

// silentIndex 模拟已接收批次但永远没有落盘通知。
type silentIndex struct{ wrappedIndex }

// Batch 丢弃本次索引写入及回调。
func (s silentIndex) Batch(*bleve.Batch) error { return nil }

// silenceNextBatch 仅替换当前句柄，重开索引后恢复真实落盘。
func silenceNextBatch(t *testing.T, db *DB) {
	m := db.indexer
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.indexes["blevePathUser"]
	require.NotNil(t, idx)
	m.indexes["blevePathUser"] = silentIndex{idx}
}

// TestDefaultSingleUpdateFailover 验证默认配置下单条更新落盘停滞后仍可读写和恢复。
func TestDefaultSingleUpdateFailover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "single.db")
	db, err := Open(path)
	require.NoError(t, err)
	defer db.Close()
	require.True(t, db.BleveHealth().Enabled)
	g := db.indexer.guard
	require.Equal(t, 30*time.Second, g.timeout)
	require.Equal(t, time.Minute, g.retry)
	// 缩短故障注入的等待时间，使用默认保护路径。
	g.timeout = time.Second
	require.NoError(t, db.Save(&blevePathUser{1, "before"}))
	silenceNextBatch(t, db)
	row := &blevePathUser{ID: 1}
	require.NoError(t, db.UpdateField(row, "Name", "during"))
	require.True(t, db.BleveHealth().Degraded)
	require.NoError(t, db.One("Name", "during", &blevePathUser{}))
	require.NoError(t, db.UpdateField(row, "Name", "latest"))
	require.NoError(t, db.One("Name", "latest", &blevePathUser{}))
	require.NoError(t, db.Close())
	reopened, err := Open(path)
	require.NoError(t, err)
	defer reopened.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, reopened.FlushBleve(ctx))
	require.False(t, reopened.BleveHealth().Degraded)
	require.NoError(t, reopened.One("Name", "latest", &blevePathUser{}))
	require.ErrorIs(t, reopened.One("Name", "before", &blevePathUser{}), ErrNotFound)
}

// TestBleveFailover 验证故障期间读取、队列溢出、显式事务和自动追平。
func TestBleveFailover(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "data.db"), BleveFailover(time.Second, 300*time.Millisecond), BleveBatchQueueSize(2))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Save(&blevePathUser{1, "old"}))
	require.False(t, db.indexer.isDirty("blevePathUser"))
	silenceNextBatch(t, db)
	require.NoError(t, db.Save(&blevePathUser{1, "new"}))
	require.True(t, db.BleveHealth().Degraded)
	for i := 2; i <= 12; i++ {
		require.NoError(t, db.Save(&blevePathUser{i, "new"}))
	}
	tx, err := db.Begin(true)
	require.NoError(t, err)
	require.NoError(t, tx.DeleteStruct(&blevePathUser{ID: 2}))
	require.NoError(t, tx.Commit())
	var found []blevePathUser
	require.NoError(t, db.Select(q.Eq("Name", "new")).Find(&found))
	require.Len(t, found, 11)
	require.ErrorIs(t, db.One("Name", "old", &blevePathUser{}), ErrNotFound)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, db.FlushBleve(ctx))
	require.Eventually(t, func() bool { return !db.indexer.isDirty("blevePathUser") }, time.Second, time.Millisecond)
	require.False(t, db.BleveHealth().Degraded)
	found = nil
	require.NoError(t, db.Find("Name", "new", &found))
	require.Len(t, found, 11)
	require.NoError(t, db.ReIndex(&blevePathUser{}))
	require.NoError(t, db.Save(&blevePathUser{13, "after"}))
	require.False(t, db.BleveHealth().Degraded)
}

// TestBleveFailoverRestart 验证关闭时保留未确认任务，重启后按序重放。
func TestBleveFailoverRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db, err := Open(path, BleveFailover(time.Second, time.Minute))
	require.NoError(t, err)
	require.NoError(t, db.Save(&blevePathUser{1, "before"}))
	silenceNextBatch(t, db)
	require.NoError(t, db.Save(&blevePathUser{1, "after"}))
	require.True(t, db.BleveHealth().Degraded)
	require.NoError(t, db.Close())
	db, err = Open(path, BleveFailover(time.Second, time.Second))
	require.NoError(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, db.FlushBleve(ctx))
	require.NoError(t, db.One("Name", "after", &blevePathUser{}))
	require.False(t, db.BleveHealth().Degraded)
}

// init 在测试进程内注册故障注入，仅对显式使用该名称的索引生效。
func init() {
	scorch.RegistryEventCallbacks["storm-test-stop-merger"] = func(e scorch.Event) bool {
		if e.Kind == scorch.EventKindPreMergeCheck {
			panic("模拟合并协程退出")
		}
		return true
	}
}

// TestBleveFailoverScorchMergerExit 使用真实 Scorch 重现合并退出、落盘停滞和自动重开。
func TestBleveFailoverScorchMergerExit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db, err := Open(path, BleveFailover(time.Second, 200*time.Millisecond))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Save(&blevePathUser{1, "first"}))
	m := db.indexer
	const table = "blevePathUser"
	m.mu.Lock()
	old := m.indexes[table]
	delete(m.indexes, table)
	m.mu.Unlock()
	require.NoError(t, old.Close())
	idx, err := bleve.OpenUsing(m.tablePath(table), map[string]any{
		"unsafe_batch": true, "eventCallbackName": "storm-test-stop-merger",
		"asyncErrorCallbackName": guardCallback,
		"scorchPersisterOptions": map[string]any{"PersisterNapUnderNumFiles": 1},
	})
	require.NoError(t, err)
	m.mu.Lock()
	m.indexes[table] = idx
	m.mu.Unlock()
	for i := 2; i <= 4 && !db.BleveHealth().Degraded; i++ {
		require.NoError(t, db.Save(&blevePathUser{i, "next"}))
	}
	require.True(t, db.BleveHealth().Degraded)
	require.NoError(t, db.Save(&blevePathUser{5, "during"}))
	require.NoError(t, db.One("Name", "during", &blevePathUser{}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, db.FlushBleve(ctx))
	require.False(t, db.BleveHealth().Degraded)
	require.False(t, m.isDirty(table))
	require.NoError(t, db.One("Name", "during", &blevePathUser{}))
}
