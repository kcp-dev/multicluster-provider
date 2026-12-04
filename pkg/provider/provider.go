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
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"sigs.k8s.io/multicluster-runtime/pkg/clusters"
	"sigs.k8s.io/multicluster-runtime/pkg/multicluster"

	kcpcache "github.com/kcp-dev/apimachinery/v2/pkg/cache"
	"github.com/kcp-dev/logicalcluster/v3"
	apisv1alpha2 "github.com/kcp-dev/sdk/apis/apis/v1alpha1"

	mcpcache "github.com/kcp-dev/multicluster-provider/pkg/cache"
	mcrecorder "github.com/kcp-dev/multicluster-provider/pkg/events/recorder"
	"github.com/kcp-dev/multicluster-provider/pkg/handlers"
)

// NewClusterFunc allows customizing the concrete cluster implementation used for
// every engaged cluster.
type NewClusterFunc func(cfg *rest.Config, clusterName logicalcluster.Name, wildcardCA mcpcache.WildcardCache, scheme *runtime.Scheme, recorderProvider mcrecorder.EventRecorderGetter) (*mcpcache.ScopedCluster, error)

// URLExtractor extracts virtual workspace URLs from an object.
type URLExtractor func(obj client.Object) ([]string, error)

// Options are the options for a provider.
type Options struct {
	// Scheme is the scheme to use for the provider.
	// If this is nil it defaults to the client-go scheme.
	Scheme *runtime.Scheme

	// EndpointSliceObject is the object type for the endpoint slice,
	// that records virtual workspace URLs of different shards.
	// If this is nil it defaults to [apisv1alpha2.APIExportEndpointSlice].
	EndpointSliceObject client.Object

	// ExtractURLsFromEndpointSlice is used to extract the URLs from the EndpointSliceObject.
	// If this is nil it defaults to [DefaultExtractURLsFromEndpointSlice].
	ExtractURLsFromEndpointSlice URLExtractor

	// ObjectToWatch is the object type the provider watches inside of
	// the virtual workspaces to observe logical clusters joining and
	// leaving the virtual workspaces.
	// If this is nil it defaults to [apisv1alpha2.APIBinding].
	ObjectToWatch client.Object

	// Log is the logger used to write any logs.
	Log *logr.Logger

	// NewCluster allows to customize the cluster instance that is being created for
	// each engaged cluster. If this is not set, it defaults to a ScopedCache that
	// uses the wildcard endpoint for its cache.
	NewCluster NewClusterFunc

	// AddFilter is called to filter objects to engage.
	// If false is returned the object is not engaged.
	AddFilter func(obj client.Object) (bool, error)

	// UpdateFilter is called to filter objects to engage.
	// If false is returned the object is not engaged.
	UpdateFilter func(obj client.Object) (bool, error)

	// Handlers are lifecycle handlers for logical clusters managed by this provider represented
	// by apibinding object.
	Handlers handlers.Handlers
}

func (opts *Options) defaults() {
	if opts.Scheme == nil {
		opts.Scheme = scheme.Scheme
	}

	if opts.EndpointSliceObject == nil {
		opts.EndpointSliceObject = &apisv1alpha2.APIExportEndpointSlice{}
	}

	if opts.ExtractURLsFromEndpointSlice == nil {
		opts.ExtractURLsFromEndpointSlice = DefaultExtractURLsFromEndpointSlice
	}

	if opts.ObjectToWatch == nil {
		opts.ObjectToWatch = &apisv1alpha2.APIBinding{}
	}

	if opts.Log == nil {
		logger := log.Log.WithName("kcp-provider")
		opts.Log = &logger
	}

	if opts.NewCluster == nil {
		opts.NewCluster = mcpcache.NewScopedCluster
	}
}

var _ multicluster.Provider = &Provider{}

// Provider is a [sigs.k8s.io/multicluster-runtime/pkg/multicluster.Provider] that
// yields each [logical cluster] (in the kcp sense) exposed via a virtual workspace
// as a cluster in the [sigs.k8s.io/multicluster-runtime] sense.
//
// [logical cluster]: https://docs.kcp.io/kcp/latest/concepts/terminology/#logical-cluster
type Provider struct {
	opts Options
	// config is the config pointing to the control plane where the endpoint slice resides.
	config *rest.Config

	// Clusters keeps track of all engaged clusters.
	Clusters clusters.Clusters[cluster.Cluster]

	// cache for the control plane where the endpoint slice resides
	cache cache.Cache

	// recorderManager manages per-cluster event recorder providers, creating
	// cluster-scoped broadcasters on engagement and stopping them on disengagement.
	recorderManager *mcrecorder.Manager

	// watchedEndpoints keeps track of which endpoints in the endpoint
	// slice are already being watched.
	watchedEndpoints map[string]*watchedEndpoint

	// queue carries endpointslice keys from the informer to the worker in
	// Start. Failures to start endpoint watchers are retried with backoff
	// by re-enqueueing the key.
	queue workqueue.TypedRateLimitingInterface[string]

	// watchEndpointFunc starts watching an endpoint.
	// Defaults to newWatchedEndpoint; override for testing.
	watchEndpointFunc func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error)

	// aggregateCache provides an aggregated view across all shard caches.
	aggregateCache *mcpcache.AggregateCache

	// endpointSliceName is the name of the watched endpoint slice, for Check.
	endpointSliceName string

	// mu guards the fields below, which the worker in Start writes and
	// Check reads.
	mu sync.Mutex
	// stopped is set when Start returns.
	stopped bool
	// sliceKey is the queue key of the last processed endpoint slice. Empty
	// until the slice has been processed once.
	sliceKey string
	// failing holds the last error of every published endpoint whose
	// watcher could not be started.
	failing map[string]error
}

// NewProvider returns a Provider.
// The config must point at the control plane containing the endpoint slice object.
func NewProvider(cfg *rest.Config, endpointSliceName string, opts Options) (*Provider, error) {
	opts.defaults()

	p := new(Provider)
	p.opts = opts
	p.config = cfg

	p.Clusters = clusters.New[cluster.Cluster]()

	c, err := cache.New(p.config, cache.Options{
		Scheme: p.opts.Scheme,
		ByObject: map[client.Object]cache.ByObject{
			p.opts.EndpointSliceObject: {
				Field: fields.SelectorFromSet(fields.Set{"metadata.name": endpointSliceName}),
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("error building cache for %T %q: %w", p.opts.EndpointSliceObject, endpointSliceName, err)
	}
	p.cache = c

	p.recorderManager = mcrecorder.NewManager(p.opts.Scheme, p.opts.Log.WithName("recorder-manager"))
	p.watchedEndpoints = map[string]*watchedEndpoint{}
	p.endpointSliceName = endpointSliceName
	p.queue = workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())
	p.watchEndpointFunc = func(ctx context.Context, cfg *rest.Config, aware multicluster.Aware) (*watchedEndpoint, error) {
		return newWatchedEndpoint(ctx, cfg, aware, &watchedEndpoint{
			opts:                 p.opts,
			onStopped:            p.requeueSlice,
			getCluster:           p.Clusters.Get,
			addCluster:           p.Clusters.Add,
			removeCluster:        p.Clusters.Remove,
			getRecorderProvider:  p.recorderManager.GetProvider,
			stopRecorderProvider: p.recorderManager.StopProvider,
		})
	}
	p.aggregateCache = mcpcache.NewAggregateCache(p.opts.Scheme)

	return p, nil
}

// Get returns the cluster with the given name as a cluster.Cluster.
func (p *Provider) Get(ctx context.Context, clusterName multicluster.ClusterName) (cluster.Cluster, error) {
	return p.Clusters.Get(ctx, clusterName)
}

// Lister returns a cache.Lister that lists objects across all shards.
func (p *Provider) Lister() mcpcache.Lister {
	return p.aggregateCache
}

// GetAggregateInformer returns an AggregateSharedIndexInformer for the given object type.
// The returned informer aggregates events from all current and future shards.
// Event handlers registered with this informer will receive events from all shards,
// and will automatically be registered with new shards as they are added.
func (p *Provider) GetAggregateInformer(obj runtime.Object) (mcpcache.AggregateSharedIndexInformer, error) {
	return p.aggregateCache.GetAggregateInformer(obj)
}

// IndexField adds an indexer to the clusters managed by this provider.
func (p *Provider) IndexField(ctx context.Context, obj client.Object, field string, extractValue client.IndexerFunc) error {
	return p.Clusters.IndexField(ctx, obj, field, extractValue)
}

// Check reports why the provider is not watching every published virtual
// workspace endpoint, or nil. It is meant to back a readiness probe: a
// provider whose endpoint watchers keep failing otherwise holds its lease and
// answers health checks while reconciling nothing so blocking the termination
// and potential recovery.
//
// Unready states: the endpoint slice has not been processed yet (including
// before Start); an endpoint watcher is failing and being retried; Start has
// returned. A slice that publishes no endpoints is ready: kcp publishes a
// shard's URL only once the export has a consumer there.
func (p *Provider) Check() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	switch {
	case p.stopped:
		return errors.New("provider has stopped")
	case p.sliceKey == "":
		return fmt.Errorf("waiting for endpoint slice %q to be observed", p.endpointSliceName)
	case len(p.failing) == 0:
		return nil
	}

	parts := make([]string, 0, len(p.failing))
	for _, url := range slices.Sorted(maps.Keys(p.failing)) {
		parts = append(parts, fmt.Sprintf("%s: %v", url, p.failing[url]))
	}
	return fmt.Errorf("not watching virtual workspace endpoint(s), retrying: %s", strings.Join(parts, "; "))
}

// Start starts the provider, watches for VW endpoints and
func (p *Provider) Start(ctx context.Context, aware multicluster.Aware) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() {
		p.mu.Lock()
		p.stopped = true
		p.mu.Unlock()
	}()
	defer func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		p.recorderManager.Stop(ctx)
	}()

	informer, err := p.cache.GetInformer(ctx, p.opts.EndpointSliceObject, cache.BlockUntilSynced(false))
	if err != nil {
		return err
	}

	// Endpoint watchers can fail to start transiently, e.g. when the virtual
	// workspace URL is published before the virtual apiserver serves discovery
	// for it. Events funnel through the rate-limited queue so failures are
	// retried with backoff instead of waiting for another endpointslice event
	// that may never come.
	defer p.queue.ShutDown()

	enqueue := func(obj any) {
		key, err := toolscache.DeletionHandlingMetaNamespaceKeyFunc(obj)
		if err != nil {
			p.opts.Log.Error(err, "failed to get key for endpointslice object", "object", obj)
			return
		}
		p.queue.Add(key)
	}

	handler, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj any) {
			p.opts.Log.V(4).Info("new endpointslice object", "object", logObject(obj.(client.Object)))
			enqueue(obj)
		},
		UpdateFunc: func(oldObj any, newObj any) {
			p.opts.Log.V(4).Info("updated endpointslice object", "object", logObject(newObj.(client.Object)))
			enqueue(newObj)
		},
		DeleteFunc: func(obj any) {
			p.opts.Log.V(4).Info("deleted endpointslice object", "object", logObject(obj.(client.Object)))
			enqueue(obj)
		},
	})
	if err != nil {
		return err
	}
	defer func() {
		if err := informer.RemoveEventHandler(handler); err != nil {
			p.opts.Log.Error(err, "failed to remove event handler")
		}
	}()

	go func() {
		<-ctx.Done()
		p.queue.ShutDown()
	}()

	go func() {
		for p.processNextEndpointSlice(ctx, aware) {
		}
	}()

	p.opts.Log.Info("starting provider")
	return p.cache.Start(ctx)
}

// processNextEndpointSlice handles a single item from the endpointslice queue.
// All watchedEndpoints mutations happen here, on a single goroutine.
func (p *Provider) processNextEndpointSlice(ctx context.Context, aware multicluster.Aware) bool {
	key, shutdown := p.queue.Get()
	if shutdown {
		return false
	}
	defer p.queue.Done(key)

	namespace, name, err := toolscache.SplitMetaNamespaceKey(key)
	if err != nil {
		p.opts.Log.Error(err, "invalid endpointslice key", "key", key)
		p.queue.Forget(key)
		return true
	}

	obj := p.opts.EndpointSliceObject.DeepCopyObject().(client.Object)
	switch err := p.cache.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj); {
	case apierrors.IsNotFound(err):
		p.stopAllWatchedEndpoints()
		p.setStatus(key, nil)
	case err != nil:
		p.opts.Log.Error(err, "failed to get endpointslice object, retrying", "key", key)
		p.queue.AddRateLimited(key)
		return true
	default:
		p.setStatus(key, nil)
		if err := p.endpointSliceUpdate(ctx, aware, obj); err != nil {
			p.opts.Log.Error(err, "failed to watch endpoints, retrying", "key", key)
			p.queue.AddRateLimited(key)
			return true
		}
	}

	p.queue.Forget(key)
	return true
}

// endpointSliceUpdate reconciles the set of watched endpoints against the
// URLs in the endpoint slice. It returns an error if any endpoint could not
// be watched, so the caller can retry; endpoints that did start are kept.
func (p *Provider) endpointSliceUpdate(ctx context.Context, aware multicluster.Aware, obj client.Object) error {
	urls, err := p.opts.ExtractURLsFromEndpointSlice(obj)
	if err != nil {
		return fmt.Errorf("error getting virtual workspace URLs from endpointslice object %q: %w", obj.GetName(), err)
	}

	failing := map[string]error{}
	for _, url := range urls {
		if we, ok := p.watchedEndpoints[url]; ok {
			if !we.stopped() {
				// endpoint is already handled
				continue
			}
			// the cache exited on its own; tear the watcher down and start over
			p.opts.Log.Info("endpoint watcher stopped, re-establishing", "url", url)
			we.cancel()
			p.aggregateCache.RemoveCache(url)
			delete(p.watchedEndpoints, url)
		}

		cfg := rest.CopyConfig(p.config)
		cfg.Host = url

		we, err := p.watchEndpointFunc(ctx, cfg, aware)
		if err != nil {
			failing[url] = err
			continue
		}
		p.watchedEndpoints[url] = we
		p.aggregateCache.AddCache(url, we.wildcardCache)
	}

	// check which watched urls can be stopped
	for watchedURL, we := range p.watchedEndpoints {
		if slices.Contains(urls, watchedURL) {
			continue
		}
		// URL no longer present in endpoint slice, cancel watch
		we.cancel()
		p.aggregateCache.RemoveCache(watchedURL)
		delete(p.watchedEndpoints, watchedURL)
	}

	p.mu.Lock()
	p.failing = failing
	p.mu.Unlock()

	var errs []error
	for _, url := range slices.Sorted(maps.Keys(failing)) {
		errs = append(errs, fmt.Errorf("failed to watch endpoint %q: %w", url, failing[url]))
	}
	return errors.Join(errs...)
}

// setStatus records the processed endpoint slice key and the failing endpoints.
func (p *Provider) setStatus(key string, failing map[string]error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sliceKey = key
	p.failing = failing
}

// requeueSlice re-enqueues the endpoint slice after an endpoint watcher's
// cache exited on its own, so the worker replaces the watcher.
func (p *Provider) requeueSlice() {
	p.mu.Lock()
	key := p.sliceKey
	p.mu.Unlock()
	if key != "" {
		p.queue.AddRateLimited(key)
	}
}

func (p *Provider) stopAllWatchedEndpoints() {
	for watchedURL, we := range p.watchedEndpoints {
		we.cancel()
		p.aggregateCache.RemoveCache(watchedURL)
	}
	p.watchedEndpoints = make(map[string]*watchedEndpoint)
}

type watchedEndpoint struct {
	cancel        context.CancelFunc
	opts          Options
	config        *rest.Config
	wildcardCache mcpcache.WildcardCache
	logger        *logr.Logger

	// done is closed when the wildcard cache has exited.
	done chan struct{}
	// onStopped is called when the wildcard cache exits while its context
	// is still live.
	onStopped func()

	getCluster           func(ctx context.Context, name multicluster.ClusterName) (cluster.Cluster, error)
	addCluster           func(ctx context.Context, name multicluster.ClusterName, cl cluster.Cluster, aware multicluster.Aware) error
	removeCluster        func(name multicluster.ClusterName)
	getRecorderProvider  func(cfg *rest.Config, clusterName logicalcluster.Name) (*mcrecorder.Provider, error)
	stopRecorderProvider func(ctx context.Context, clusterName logicalcluster.Name)
}

func newWatchedEndpoint(ctx context.Context, cfg *rest.Config, aware multicluster.Aware, we *watchedEndpoint) (*watchedEndpoint, error) {
	ctx, cancel := context.WithCancel(ctx)
	we.cancel = cancel
	we.config = cfg
	we.done = make(chan struct{})

	wildcardCache, err := mcpcache.NewWildcardCache(we.config, cache.Options{Scheme: we.opts.Scheme})
	if err != nil {
		we.cancel()
		return nil, fmt.Errorf("error starting cache: %w", err)
	}
	we.wildcardCache = wildcardCache

	logger := we.opts.Log.WithValues("url", cfg.Host)
	we.logger = &logger

	if err := we.start(ctx, aware); err != nil {
		we.cancel()
		we.logger.Error(err, "error starting endpoint watcher")
		return nil, err
	}

	return we, nil
}

func logObject(obj client.Object) map[string]string {
	data := map[string]string{
		"name":      obj.GetName(),
		"namespace": obj.GetNamespace(),
	}

	if cluster := obj.GetAnnotations()["kcp.io/cluster"]; cluster != "" {
		data["cluster"] = cluster
	}

	if workspace := obj.GetAnnotations()["kcp.io/path"]; workspace != "" {
		data["workspace"] = workspace
	}

	return data
}

func (we *watchedEndpoint) start(ctx context.Context, aware multicluster.Aware) error {
	informer, err := we.wildcardCache.GetInformer(ctx, we.opts.ObjectToWatch, cache.BlockUntilSynced(false))
	if err != nil {
		return fmt.Errorf("failed to get %T informer: %w", we.opts.ObjectToWatch, err)
	}

	handler, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj any) {
			t := obj.(client.Object)
			we.logger.V(4).Info("new endpoint object", "object", logObject(t))
			if filter := we.opts.AddFilter; filter != nil {
				accept, err := filter(t)
				if err != nil {
					we.logger.Error(err, "error in filter function")
					return
				}
				if !accept {
					return
				}
			}
			if err := we.update(ctx, t, aware); err != nil {
				we.logger.Error(err, "unexpected error handling add event")
			}
			we.opts.Handlers.RunOnAdd(t)
		},
		UpdateFunc: func(oldObj any, newObj any) {
			t := newObj.(client.Object)
			we.logger.V(4).Info("updated endpoint object", "object", logObject(t))
			if filter := we.opts.UpdateFilter; filter != nil {
				accept, err := filter(t)
				if err != nil {
					we.logger.Error(err, "error in filter function")
					return
				}
				if !accept {
					return
				}
			}
			if err := we.update(ctx, t, aware); err != nil {
				we.logger.Error(err, "unexpected error handling update event")
			}
			we.opts.Handlers.RunOnUpdate(oldObj.(client.Object), t)
		},
		DeleteFunc: func(obj any) {
			t, ok := obj.(client.Object)
			if !ok {
				tombstone, ok := obj.(toolscache.DeletedFinalStateUnknown)
				if !ok {
					we.logger.Error(nil, "couldn't get object from tombstone", "obj", logObject(t))
					return
				}
				t, ok = tombstone.Obj.(client.Object)
				if !ok {
					we.logger.Error(nil, "tombstone contained object that is not expected", "obj", logObject(t))
					return
				}
			}
			we.logger.V(4).Info("deleted endpoint object", "object", logObject(t))
			clusterName := logicalcluster.From(t)

			shInf, _, _, err := we.wildcardCache.GetSharedInformer(we.opts.ObjectToWatch)
			if err != nil {
				we.logger.Error(err, "failed to get shared informer for delete check", "cluster", clusterName)
				return
			}

			keys, err := shInf.GetIndexer().IndexKeys(kcpcache.ClusterIndexName, clusterName.String())
			if err != nil {
				we.logger.Error(err, "failed to get index keys", "cluster", clusterName)
				return
			}

			if len(keys) > 0 {
				return
			}

			we.stopRecorderProvider(ctx, clusterName)
			we.removeCluster(multicluster.ClusterName(clusterName.String()))
			we.opts.Handlers.RunOnDelete(t)
		},
	})
	if err != nil {
		return fmt.Errorf("error adding event handler: %w", err)
	}

	go func() {
		defer informer.RemoveEventHandler(handler) //nolint:errcheck
		if err := we.wildcardCache.Start(ctx); err != nil {
			we.logger.Error(err, "error in cache for endpoint")
		}
		close(we.done)
		if ctx.Err() == nil && we.onStopped != nil {
			we.onStopped()
		}
	}()

	return nil
}

// stopped reports whether the wildcard cache has exited.
func (we *watchedEndpoint) stopped() bool {
	select {
	case <-we.done:
		return true
	default:
		return false
	}
}

func (we *watchedEndpoint) update(ctx context.Context, obj client.Object, aware multicluster.Aware) error {
	clusterName := logicalcluster.From(obj)

	// check if cluster already exists before creating. There is small chance for race but its ok.
	if _, err := we.getCluster(ctx, multicluster.ClusterName(clusterName.String())); err == nil {
		return nil
	}

	recorder, err := we.getRecorderProvider(we.config, clusterName)
	if err != nil {
		return fmt.Errorf("failed to get broadcaster: %w", err)
	}

	// create new scoped cluster.
	cl, err := we.opts.NewCluster(we.config, clusterName, we.wildcardCache, we.opts.Scheme, recorder)
	if err != nil {
		return fmt.Errorf("failed to create cluster %q: %w", clusterName, err)
	}

	if err := we.addCluster(ctx, multicluster.ClusterName(clusterName.String()), cl, aware); err != nil {
		return fmt.Errorf("failed to add cluster %q: %w", clusterName, err)
	}

	return nil
}
