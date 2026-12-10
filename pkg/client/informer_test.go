// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0044"
	apiv0045 "github.com/SlinkyProject/slurm-client/api/v0045"
	"github.com/SlinkyProject/slurm-client/pkg/cache"
	"github.com/SlinkyProject/slurm-client/pkg/client/token"
	"github.com/SlinkyProject/slurm-client/pkg/event"
	"github.com/SlinkyProject/slurm-client/pkg/object"
)

// Add callbacks race with cache refreshes, and may themselves access the cache.
// Capture the initial-list flag under the mutex, but release it before calling out.
func TestInformerAddEventDuringRefresh(t *testing.T) {
	i := newInformer(api.ObjectTypeV0044JobInfo, &emptyClient{}, defaultSyncPeriod).(*informerCache)
	var calls atomic.Int32
	i.SetEventHandler(cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(_ interface{}, _ bool) {
			i.mu.Lock()
			calls.Add(1)
			i.mu.Unlock()
		},
	})
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		for n := range 1000 {
			i.mu.Lock()
			i.dirty = n%2 == 0
			i.mu.Unlock()
		}
	})
	wg.Go(func() {
		<-start
		for range 1000 {
			i.doHandler(event.Event{Type: event.Added, Object: &api.V0044JobInfo{}})
		}
	})
	close(start)
	wg.Wait()
	if got := calls.Load(); got != 1000 {
		t.Fatalf("received %d add events, want 1000", got)
	}
}

func TestInformerHandlerCanUnregister(t *testing.T) {
	for _, eventType := range []event.EventType{event.Added, event.Modified, event.Deleted} {
		t.Run(string(eventType), func(t *testing.T) {
			i := newInformer(api.ObjectTypeV0044JobInfo, &emptyClient{}, defaultSyncPeriod).(*informerCache)
			calls := 0
			callback := func(any) {
				i.UnsetEventHandler()
				calls++
			}
			i.SetEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc:    callback,
				UpdateFunc: func(_, obj any) { callback(obj) },
				DeleteFunc: callback,
			})
			evt := event.Event{Type: eventType, Object: &api.V0044JobInfo{}, ObjectOld: &api.V0044JobInfo{}}
			i.doHandler(evt)
			i.doHandler(evt)
			if calls != 1 {
				t.Fatalf("received %d callbacks after unregistering, want 1", calls)
			}
		})
	}
}

func TestInformerConcurrentHandlerRegistration(t *testing.T) {
	i := newInformer(api.ObjectTypeV0044JobInfo, &emptyClient{}, defaultSyncPeriod).(*informerCache)
	var calls atomic.Int32
	callback := func(any) { calls.Add(1) }
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    callback,
		UpdateFunc: func(_, obj any) { callback(obj) },
		DeleteFunc: callback,
	}
	events := []event.Event{
		{Type: event.Added, Object: &api.V0044JobInfo{}},
		{Type: event.Modified, Object: &api.V0044JobInfo{}, ObjectOld: &api.V0044JobInfo{}},
		{Type: event.Deleted, Object: &api.V0044JobInfo{}},
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		<-start
		for range 1000 {
			i.SetEventHandler(handler)
			i.UnsetEventHandler()
		}
	})
	wg.Go(func() {
		<-start
		for range 1000 {
			for _, evt := range events {
				i.mu.Lock()
				i.pushEvent(evt)
				i.mu.Unlock()
				select {
				case queued := <-i.eventCh:
					i.doHandler(queued)
				default:
				}
			}
		}
	})
	close(start)
	wg.Wait()
	i.SetEventHandler(handler)
	before := calls.Load()
	for _, evt := range events {
		i.doHandler(evt)
	}
	if got := int(calls.Load() - before); got != len(events) {
		t.Fatalf("received %d callbacks after registering again, want %d", got, len(events))
	}
}

func newInformerWithData(objectType object.ObjectType, cache map[object.ObjectKey]*cacheEntry) *informerCache {
	fakeReader := &emptyClient{}
	ic := newInformer(objectType, fakeReader, defaultSyncPeriod)
	i, ok := ic.(*informerCache)
	if !ok {
		panic("failed to convert to *informerCache")
	}
	i.cache = cache
	return i
}

// waitForEvents waits for the event handler to record want events, so that the
// counts are final and safe to read once the caller asserts on them. Draining
// eventCh is not enough, the informer runs each handler in its own go-routine.
func waitForEvents(t *testing.T, want int64, counts ...*int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got int64
		for _, count := range counts {
			got += atomic.LoadInt64(count)
		}
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("event handler recorded %v events, want %v", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func Test_informerCache_processObjects(t *testing.T) {
	node0 := &api.V0044Node{
		Name: ptr.To("node-0"),
	}
	now := time.Now()
	type testCase struct {
		name          string
		object        *api.V0044Node
		objectType    object.ObjectType
		cache         map[object.ObjectKey]*cacheEntry
		list          object.ObjectList
		syncErr       bool
		wantCacheLen  int
		wantAddCnt    int64
		wantModifyCnt int64
		wantDeleteCnt int64
		wantSyncErr   error
	}
	tests := []testCase{
		func() testCase {
			return testCase{
				name:       "add",
				object:     node0,
				objectType: node0.GetType(),
				cache:      make(map[object.ObjectKey]*cacheEntry),
				list: &api.V0044NodeObjectList{
					Items: []api.V0044Node{
						*node0.DeepCopy(),
					},
				},
				wantCacheLen: 1,
				wantAddCnt:   1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "modify",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: time.Now(),
						object: func() object.Object {
							node := node0.DeepCopy()
							node.Comment = ptr.To("foo")
							return node
						}(),
						dirty: false,
					},
				},
				list: &api.V0044NodeObjectList{
					Items: []api.V0044Node{
						*node0.DeepCopy(),
					},
				},
				wantCacheLen:  1,
				wantModifyCnt: 1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "no modify",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: time.Now(),
						object:     node0.DeepCopy(),
						dirty:      false,
					},
				},
				list: &api.V0044NodeObjectList{
					Items: []api.V0044Node{
						*node0.DeepCopy(),
					},
				},
				wantCacheLen: 1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "delete",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: time.Now(),
						object:     node0.DeepCopy(),
						dirty:      false,
					},
				},
				list:          &api.V0044NodeObjectList{},
				syncErr:       true,
				wantCacheLen:  0,
				wantDeleteCnt: 1,
				wantSyncErr:   nil,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "delete dirty, no object",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						dirty: true,
					},
				},
				list: &api.V0044NodeObjectList{
					Items: []api.V0044Node{},
				},
				syncErr:      true,
				wantCacheLen: 0,
				wantSyncErr:  nil,
			}
		}(),
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stopCh := make(chan struct{})
			var addCnt int64
			var modifyCnt int64
			var deleteCnt int64
			i := newInformerWithData(tt.objectType, tt.cache)
			i.SetEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc: func(obj any) {
					atomic.AddInt64(&addCnt, 1)
				},
				UpdateFunc: func(oldObj, newObj any) {
					atomic.AddInt64(&modifyCnt, 1)
				},
				DeleteFunc: func(obj any) {
					atomic.AddInt64(&deleteCnt, 1)
				},
			})
			if tt.syncErr {
				i.syncErrorGet[tt.object.GetKey()] = errors.New("error")
			}

			i.processObjects(tt.list)
			wantEvents := int64(len(i.eventCh))
			go i.runHandler(stopCh)
			waitForEvents(t, wantEvents, &addCnt, &modifyCnt, &deleteCnt)
			close(stopCh)

			syncErr := i.syncErrorGet[tt.object.GetKey()]
			if len(i.cache) != len(tt.list.GetItems()) {
				t.Errorf("len(cache) = %v, want %v", len(i.cache), tt.wantCacheLen)
			}
			if got := atomic.LoadInt64(&addCnt); got != tt.wantAddCnt {
				t.Errorf("processObjects() add events = %v, want %v", got, tt.wantAddCnt)
			}
			if got := atomic.LoadInt64(&modifyCnt); got != tt.wantModifyCnt {
				t.Errorf("processObjects() modify events = %v, want %v", got, tt.wantModifyCnt)
			}
			if got := atomic.LoadInt64(&deleteCnt); got != tt.wantDeleteCnt {
				t.Errorf("processObjects() delete events = %v, want %v", got, tt.wantDeleteCnt)
			}
			if !errors.Is(syncErr, tt.wantSyncErr) {
				t.Errorf("processObjects() got syncErr = %v, want %v", syncErr, tt.wantSyncErr)
			}
			for _, entry := range i.cache {
				if now.After(entry.lastUpdate) {
					t.Errorf("entry %v : now %v not after lastUpdate %v", entry.object.GetKey(), now, entry.lastUpdate)
				}
			}
		})
	}
}

func Test_informerCache_processObject(t *testing.T) {
	node0 := &api.V0044Node{
		Name: ptr.To("node-0"),
	}
	oneHourAgo := time.Now().Add(time.Duration(-1) * time.Hour)
	type testCase struct {
		name          string
		object        *api.V0044Node
		objectType    object.ObjectType
		cache         map[object.ObjectKey]*cacheEntry
		obj           object.Object
		syncErr       bool
		wantCacheLen  int
		wantAddCnt    int64
		wantModifyCnt int64
		wantDeleteCnt int64
		wantSyncErr   error
	}
	tests := []testCase{
		func() testCase {
			return testCase{
				name:         "add",
				object:       node0,
				objectType:   node0.GetType(),
				cache:        make(map[object.ObjectKey]*cacheEntry),
				obj:          node0.DeepCopy(),
				wantCacheLen: 1,
				wantAddCnt:   1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "no modify",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: time.Now(),
						object:     node0.DeepCopy(),
						dirty:      false,
					},
				},
				obj:          node0.DeepCopy(),
				wantCacheLen: 1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "modify",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: time.Now(),
						object: func() object.Object {
							node := node0.DeepCopy()
							node.Comment = ptr.To("foo")
							return node
						}(),
						dirty: false,
					},
				},
				obj:           node0.DeepCopy(),
				wantCacheLen:  1,
				wantModifyCnt: 1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "add, dirty, no object",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						dirty: true,
					},
				},
				obj:          node0.DeepCopy(),
				wantCacheLen: 1,
				wantAddCnt:   1,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "clear syncErr when object returns successfully with object",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						lastUpdate: oneHourAgo,
						object:     node0,
						dirty:      true,
					},
				},
				obj:          node0.DeepCopy(),
				syncErr:      true,
				wantCacheLen: 1,
				wantSyncErr:  nil,
			}
		}(),
		func() testCase {
			return testCase{
				name:       "clear syncErr when object returns successfully without object",
				object:     node0,
				objectType: node0.GetType(),
				cache: map[object.ObjectKey]*cacheEntry{
					node0.GetKey(): {
						dirty: true,
					},
				},
				obj:          node0.DeepCopy(),
				syncErr:      true,
				wantCacheLen: 1,
				wantAddCnt:   1,
				wantSyncErr:  nil,
			}
		}(),
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stopCh := make(chan struct{})
			var addCnt int64
			var modifyCnt int64
			var deleteCnt int64
			i := newInformerWithData(tt.objectType, tt.cache)
			i.SetEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc: func(obj any) {
					atomic.AddInt64(&addCnt, 1)
				},
				UpdateFunc: func(oldObj, newObj any) {
					atomic.AddInt64(&modifyCnt, 1)
				},
				DeleteFunc: func(obj any) {
					atomic.AddInt64(&deleteCnt, 1)
				},
			})
			if tt.syncErr {
				i.syncErrorGet[tt.object.GetKey()] = errors.New("error")
			}

			i.processObject(tt.obj)
			wantEvents := int64(len(i.eventCh))
			go i.runHandler(stopCh)
			waitForEvents(t, wantEvents, &addCnt, &modifyCnt, &deleteCnt)
			close(stopCh)

			syncErr := i.syncErrorGet[tt.object.GetKey()]
			if len(i.cache) != tt.wantCacheLen {
				t.Errorf("len(cache) = %v, want %v", len(i.cache), tt.wantCacheLen)
			}
			if got := atomic.LoadInt64(&addCnt); got != tt.wantAddCnt {
				t.Errorf("processObject() add events = %v, want %v", got, tt.wantAddCnt)
			}
			if got := atomic.LoadInt64(&modifyCnt); got != tt.wantModifyCnt {
				t.Errorf("processObject() modify events = %v, want %v", got, tt.wantModifyCnt)
			}
			if got := atomic.LoadInt64(&deleteCnt); got != tt.wantDeleteCnt {
				t.Errorf("processObject() delete events = %v, want %v", got, tt.wantDeleteCnt)
			}
			if !errors.Is(syncErr, tt.wantSyncErr) {
				t.Errorf("processObject() got syncErr = %v, want %v", syncErr, tt.wantSyncErr)
			}
		})
	}
}

func Test_informerCache_GetRefreshCacheWithFullSyncQueue(t *testing.T) {
	type testCase struct {
		name        string
		obj         object.Object
		wantErr     error
		wantLockErr bool
	}
	tests := []testCase{
		func() testCase {
			node := &api.V0044Node{
				Name: ptr.To("node-0"),
			}
			return testCase{
				name:    "full sync queue",
				obj:     node,
				wantErr: context.DeadlineExceeded,
			}
		}(),
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := newInformerWithData(tt.obj.GetType(), map[object.ObjectKey]*cacheEntry{})
			i.started = true
			for range cap(i.syncObjCh) {
				i.syncObjCh <- object.ObjectKey("queued")
			}

			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				got := tt.obj.DeepCopyObject().(object.Object)
				done <- i.Get(ctx, tt.obj.GetKey(), got, &GetOptions{RefreshCache: true})
			}()

			select {
			case err := <-done:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("informerCache.Get(%q, RefreshCache) error = %v, want %v", tt.obj.GetKey(), err, tt.wantErr)
				}
			case <-time.After(250 * time.Millisecond):
				t.Fatalf("informerCache.Get(%q, RefreshCache) blocked after context deadline with a full sync queue", tt.obj.GetKey())
			}

			lockAcquired := make(chan struct{})
			go func() {
				i.mu.Lock()
				defer i.mu.Unlock()
				close(lockAcquired)
			}()
			select {
			case <-lockAcquired:
				if tt.wantLockErr {
					t.Errorf("informerCache.Get(%q, RefreshCache) cache mutex was unlocked, want locked", tt.obj.GetKey())
				}
			case <-time.After(250 * time.Millisecond):
				if !tt.wantLockErr {
					t.Fatalf("informerCache.Get(%q, RefreshCache) left cache mutex locked after sync queue timeout", tt.obj.GetKey())
				}
			}
		})
	}
}

func Test_informerCache_ListRefreshCacheWithFullSyncQueue(t *testing.T) {
	type testCase struct {
		name        string
		objectType  object.ObjectType
		list        object.ObjectList
		wantErr     error
		wantLockErr bool
	}
	tests := []testCase{
		{
			name:       "full sync queue",
			objectType: api.ObjectTypeV0044Node,
			list:       &api.V0044NodeObjectList{},
			wantErr:    context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := newInformerWithData(tt.objectType, map[object.ObjectKey]*cacheEntry{})
			i.started = true
			for range cap(i.syncCh) {
				i.syncCh <- struct{}{}
			}

			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				done <- i.List(ctx, tt.list, &ListOptions{RefreshCache: true})
			}()

			select {
			case err := <-done:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("informerCache.List(%s, RefreshCache) error = %v, want %v", tt.list.GetType(), err, tt.wantErr)
				}
			case <-time.After(250 * time.Millisecond):
				t.Fatalf("informerCache.List(%s, RefreshCache) blocked after context deadline with a full sync queue", tt.list.GetType())
			}

			lockAcquired := make(chan struct{})
			go func() {
				i.mu.Lock()
				defer i.mu.Unlock()
				close(lockAcquired)
			}()
			select {
			case <-lockAcquired:
				if tt.wantLockErr {
					t.Errorf("informerCache.List(%s, RefreshCache) cache mutex was unlocked, want locked", tt.list.GetType())
				}
			case <-time.After(250 * time.Millisecond):
				if !tt.wantLockErr {
					t.Fatalf("informerCache.List(%s, RefreshCache) left cache mutex locked after sync queue timeout", tt.list.GetType())
				}
			}
		})
	}
}

////////////////////////////////////////////////////////////////////////////////

// jobClient answers every Get with a job whose ID is the requested key.
type jobClient struct{ emptyClient }

func (f *jobClient) Get(_ context.Context, key object.ObjectKey, obj object.Object, _ ...GetOption) error {
	return obj.SetKey(key)
}

func TestInformerGetRefreshCacheSkipsBatch(t *testing.T) {
	i := newInformer(api.ObjectTypeV0044JobInfo, &jobClient{}, defaultSyncPeriod).(*informerCache)
	stopCh := make(chan struct{})
	defer close(stopCh)
	go i.Run(stopCh)
	for !i.HasStarted() {
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	if err := i.Get(t.Context(), "42", &api.V0044JobInfo{}, &GetOptions{RefreshCache: true}); err != nil {
		t.Fatalf("Get(RefreshCache) error = %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("Get(RefreshCache) took %v, want it to fetch right away", elapsed)
	}
}

func TestInformerListRefreshCacheSkipsBatch(t *testing.T) {
	i := newInformer(api.ObjectTypeV0044JobInfo, &emptyClient{}, defaultSyncPeriod).(*informerCache)
	stopCh := make(chan struct{})
	defer close(stopCh)
	go i.Run(stopCh)
	for !i.HasStarted() {
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	if err := i.List(t.Context(), &api.V0044JobInfoObjectList{}, &ListOptions{RefreshCache: true}); err != nil {
		t.Fatalf("List(RefreshCache) error = %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("List(RefreshCache) took %v, want it to list right away", elapsed)
	}
}

// blockingJobClient holds each Get until release closes and names the job by call order.
type blockingJobClient struct {
	emptyClient
	release             chan struct{}
	calls, running, max atomic.Int32
}

func (f *blockingJobClient) Get(_ context.Context, key object.ObjectKey, obj object.Object, _ ...GetOption) error {
	n := f.running.Add(1)
	defer f.running.Add(-1)
	for m := f.max.Load(); n > m && !f.max.CompareAndSwap(m, n); m = f.max.Load() {
	}
	<-f.release
	if err := obj.SetKey(key); err != nil {
		return err
	}
	obj.(*api.V0044JobInfo).Name = ptr.To(strconv.Itoa(int(f.calls.Add(1))))
	return nil
}

func TestInformerGetRefreshCacheSerializesPerKey(t *testing.T) {
	reader := &blockingJobClient{release: make(chan struct{})}
	i := newInformer(api.ObjectTypeV0044JobInfo, reader, defaultSyncPeriod).(*informerCache)
	stopCh := make(chan struct{})
	defer close(stopCh)
	go i.Run(stopCh)
	for !i.HasStarted() {
		time.Sleep(time.Millisecond)
	}

	refresh := func() <-chan *api.V0044JobInfo {
		got := make(chan *api.V0044JobInfo, 1)
		go func() {
			job := &api.V0044JobInfo{}
			if err := i.Get(t.Context(), "42", job, &GetOptions{RefreshCache: true}); err != nil {
				t.Errorf("Get(RefreshCache) error = %v", err)
			}
			got <- job
		}()
		return got
	}
	refresh()
	for reader.running.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	// Request again while the first fetch is in flight, then let both complete.
	second := refresh()
	for {
		i.mu.RLock()
		queued := i.fetching["42"]
		i.mu.RUnlock()
		if queued {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(reader.release)

	if got := ptr.Deref((<-second).Name, ""); got != "2" {
		t.Errorf("second refresh returned fetch %q, want the fetch that started after it (2)", got)
	}
	if got := reader.max.Load(); got != 1 {
		t.Errorf("max concurrent fetches for one key = %d, want 1", got)
	}
}

type emptyClient struct{}

func (f *emptyClient) RequeueJob(ctx context.Context, job *apiv0045.V0045JobInfo, opts ...RequeueOption) error {
	return nil
}

// Create implements Client.
func (f *emptyClient) Create(ctx context.Context, obj object.Object, req any, opts ...CreateOption) error {
	return nil
}

// Delete implements Client.
func (f *emptyClient) Delete(ctx context.Context, obj object.Object, opts ...DeleteOption) error {
	return nil
}

// Update implements Client.
func (f *emptyClient) Update(ctx context.Context, obj object.Object, req any, opts ...UpdateOption) error {
	return nil
}

// Get implements Client.
func (f *emptyClient) Get(ctx context.Context, key object.ObjectKey, obj object.Object, opts ...GetOption) error {
	return nil
}

// List implements Client.
func (f *emptyClient) List(ctx context.Context, list object.ObjectList, opts ...ListOption) error {
	return nil
}

// GetInformer implements Client.
func (f *emptyClient) GetInformer(objectType object.ObjectType) InformerCache {
	return nil
}

// GetServer implements Client.
func (f *emptyClient) GetServer() string {
	return ""
}

// GetServer implements Client.
func (f *emptyClient) SetServer(server string) {
}

// GetToken implements Client.
func (f *emptyClient) GetToken() string {
	return ""
}

// SetTokenProvider implements Client.
func (f *emptyClient) SetTokenProvider(tokenProvider token.Provider) {
}

// Start implements Client.
func (f *emptyClient) Start(ctx context.Context) {
}

// Stop implements Client.
func (f *emptyClient) Stop() {
}

// Stop implements Client.
func (f *emptyClient) Versioned() VersionedClients {
	return VersionedClients{}
}

var _ Client = &emptyClient{}

// hangingClient holds every Get and List until its context is canceled.
type hangingClient struct{ emptyClient }

func (f *hangingClient) Get(ctx context.Context, _ object.ObjectKey, _ object.Object, _ ...GetOption) error {
	<-ctx.Done()
	return ctx.Err()
}

func (f *hangingClient) List(ctx context.Context, _ object.ObjectList, _ ...ListOption) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestInformerStopCancelsInflightFetch(t *testing.T) {
	i := newInformer(api.ObjectTypeV0044JobInfo, &hangingClient{}, defaultSyncPeriod).(*informerCache)
	stopCh := make(chan struct{})
	go i.Run(stopCh)
	for !i.HasStarted() {
		time.Sleep(time.Millisecond)
	}
	if err := i.refresh(t.Context(), "42"); err != nil {
		t.Fatal(err)
	}
	i.syncCh <- struct{}{}
	for {
		i.mu.RLock()
		inflight := i.listing && len(i.fetching) > 0
		i.mu.RUnlock()
		if inflight {
			break
		}
		time.Sleep(time.Millisecond)
	}

	close(stopCh)
	deadline := time.Now().Add(time.Second)
	for {
		i.mu.RLock()
		done := !i.listing && len(i.fetching) == 0
		i.mu.RUnlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("fetch workers still running after stopCh closed")
		}
		time.Sleep(time.Millisecond)
	}
}
