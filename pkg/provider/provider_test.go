/*
Copyright 2025 The kcp Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-logr/logr/testr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"

	"sigs.k8s.io/multicluster-runtime/pkg/clusters"
	"sigs.k8s.io/multicluster-runtime/pkg/multicluster"

	mcpcache "github.com/kcp-dev/multicluster-provider/pkg/cache"
)

type mockAware struct{}

func (m *mockAware) Engage(ctx context.Context, name multicluster.ClusterName, clstr cluster.Cluster) error {
	return nil
}

func testProvider(t *testing.T, extractURLs func(client.Object) ([]string, error)) *Provider {
	t.Helper()
	logger := testr.New(t)

	p := &Provider{
		opts: Options{
			Scheme:                       scheme.Scheme,
			ExtractURLsFromEndpointSlice: extractURLs,
			Log:                          &logger,
		},
		config:            &rest.Config{Host: "https://kcp.example.com"},
		Clusters:          clusters.New[cluster.Cluster](),
		watchedEndpoints:  map[string]*watchedEndpoint{},
		queue:             workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		aggregateCache:    mcpcache.NewAggregateCache(scheme.Scheme),
		endpointSliceName: "test",
	}

	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		_, cancel := context.WithCancel(ctx)
		return &watchedEndpoint{
			cancel: cancel,
		}, nil
	}

	return p
}

func TestEndpointSliceUpdate(t *testing.T) {
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	t.Log("Start with no VWs")
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.Empty(t, p.watchedEndpoints)

	t.Log("Add two URLs")
	vwURLs = []string{
		"https://kcp.example.com/services/apiexport/default/export-1",
		"https://kcp.example.com/services/apiexport/default/export-2",
	}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Len(t, p.watchedEndpoints, 2)
	assert.Contains(t, p.watchedEndpoints, vwURLs[0])
	assert.Contains(t, p.watchedEndpoints, vwURLs[1])

	t.Log("Add one more URL")
	vwURLs = []string{
		"https://kcp.example.com/services/apiexport/default/export-1",
		"https://kcp.example.com/services/apiexport/default/export-2",
		"https://kcp.example.com/services/apiexport/default/export-3",
	}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Len(t, p.watchedEndpoints, 3)
	assert.Contains(t, p.watchedEndpoints, vwURLs[2])

	t.Log("Remove all URLs — endpoints are cancelled and removed")
	vwURLs = []string{}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Empty(t, p.watchedEndpoints)

	t.Log("Re-add a previously removed URL — should be re-watched")
	vwURLs = []string{
		"https://kcp.example.com/services/apiexport/default/export-1",
	}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Len(t, p.watchedEndpoints, 1)
	assert.Contains(t, p.watchedEndpoints, vwURLs[0])
}

func TestEndpointSliceUpdate_RetryAfterFailure(t *testing.T) {
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	failing := true
	callCount := 0
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		callCount++
		if failing {
			return nil, errors.New("virtual workspace not serving yet")
		}
		_, cancel := context.WithCancel(ctx)
		return &watchedEndpoint{cancel: cancel}, nil
	}

	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	t.Log("Watcher start fails — the error surfaces and the URL stays unwatched")
	vwURLs = []string{"https://kcp.example.com/endpoint-1"}
	require.Error(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Empty(t, p.watchedEndpoints)
	assert.Equal(t, 1, callCount)

	t.Log("A retry with the same object picks the URL up again")
	failing = false
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Len(t, p.watchedEndpoints, 1)
	assert.Contains(t, p.watchedEndpoints, vwURLs[0])
	assert.Equal(t, 2, callCount)
}

func TestEndpointSliceUpdate_PartialFailureKeepsHealthyEndpoints(t *testing.T) {
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		if cfg.Host == "https://kcp.example.com/endpoint-2" {
			return nil, errors.New("virtual workspace not serving yet")
		}
		_, cancel := context.WithCancel(ctx)
		return &watchedEndpoint{cancel: cancel}, nil
	}

	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	vwURLs = []string{
		"https://kcp.example.com/endpoint-1",
		"https://kcp.example.com/endpoint-2",
	}
	require.Error(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Len(t, p.watchedEndpoints, 1)
	assert.Contains(t, p.watchedEndpoints, vwURLs[0])
}

func TestEndpointSliceUpdate_IdempotentAdd(t *testing.T) {
	callCount := 0
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		callCount++
		_, cancel := context.WithCancel(ctx)
		return &watchedEndpoint{cancel: cancel}, nil
	}

	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	vwURLs = []string{"https://kcp.example.com/endpoint-1"}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Equal(t, 1, callCount)

	// Same URL again — should not call watchEndpointFunc a second time.
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	assert.Equal(t, 1, callCount)
}

func TestCheck(t *testing.T) {
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	failing := true
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		if failing {
			return nil, errors.New("connection refused")
		}
		_, cancel := context.WithCancel(ctx)
		return &watchedEndpoint{cancel: cancel}, nil
	}

	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	t.Log("Slice not yet observed")
	err := p.Check()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `endpoint slice "test"`)

	t.Log("Slice observed with no endpoints is ready")
	p.setStatus("test", nil)
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.NoError(t, p.Check())

	t.Log("Failing endpoint is reported with its error")
	vwURLs = []string{"https://kcp.example.com/endpoint-1"}
	require.Error(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	err = p.Check()
	require.Error(t, err)
	assert.Contains(t, err.Error(), vwURLs[0])
	assert.Contains(t, err.Error(), "connection refused")

	t.Log("URL dropped from the slice clears its failure")
	vwURLs = nil
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.NoError(t, p.Check())

	t.Log("Successful retry clears the failure")
	vwURLs = []string{"https://kcp.example.com/endpoint-1"}
	require.Error(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.Error(t, p.Check())
	failing = false
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.NoError(t, p.Check())

	t.Log("Stopped provider is unready")
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	err = p.Check()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stopped")
}

func TestEndpointSliceUpdate_ReplacesStoppedWatcher(t *testing.T) {
	var vwURLs []string
	extractURLs := func(_ client.Object) ([]string, error) {
		return vwURLs, nil
	}

	p := testProvider(t, extractURLs)
	var created []*watchedEndpoint
	var contexts []context.Context
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		ctx, cancel := context.WithCancel(ctx)
		we := &watchedEndpoint{cancel: cancel, done: make(chan struct{})}
		created = append(created, we)
		contexts = append(contexts, ctx)
		return we, nil
	}

	aware := &mockAware{}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "test"}}

	vwURLs = []string{"https://kcp.example.com/endpoint-1"}
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.Len(t, created, 1)

	t.Log("A running watcher is left alone")
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.Len(t, created, 1)

	t.Log("A watcher whose cache exited is torn down and replaced")
	close(created[0].done)
	require.NoError(t, p.endpointSliceUpdate(t.Context(), aware, obj))
	require.Len(t, created, 2)
	assert.Same(t, created[1], p.watchedEndpoints[vwURLs[0]])
	require.Error(t, contexts[0].Err(), "old watcher must be cancelled")
	require.NoError(t, contexts[1].Err())
}

func TestRequeueSlice(t *testing.T) {
	p := testProvider(t, func(_ client.Object) ([]string, error) { return nil, nil })

	t.Log("Nothing to requeue before the slice was observed")
	p.requeueSlice()
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 0, p.queue.Len())

	p.setStatus("test", nil)
	p.requeueSlice()
	require.Eventually(t, func() bool { return p.queue.Len() == 1 }, 5*time.Second, 10*time.Millisecond)
	key, _ := p.queue.Get()
	assert.Equal(t, "test", key)
}
