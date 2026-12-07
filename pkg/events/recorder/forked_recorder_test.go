/*
Copyright 2026 The kcp Authors.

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

package recorder

import (
	"testing"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/testr"
	"github.com/stretchr/testify/require"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/tools/record"
)

// mockRecorder implements events.EventRecorderLogger, but not
// events.AnnotatedEventRecorder.
type mockRecorder struct {
	eventfCalls int
}

func (r *mockRecorder) Eventf(runtime.Object, runtime.Object, string, string, string, string, ...any) {
	r.eventfCalls++
}

func (r *mockRecorder) WithLogger(logr.Logger) events.EventRecorderLogger {
	return r
}

type mockBroadcaster struct {
	events.EventBroadcaster
	rec *mockRecorder
}

func (b *mockBroadcaster) NewRecorder(*runtime.Scheme, string) events.EventRecorderLogger {
	return b.rec
}

func TestLazyRecorder_AnnotatedEventfUnsupported(t *testing.T) {
	clientset := fake.NewClientset()
	rec := &mockRecorder{}
	p := &Provider{
		scheme:    scheme.Scheme,
		logger:    testr.New(t),
		evtClient: clientset.CoreV1().Events(""),
		makeBroadcaster: func() (record.EventBroadcaster, events.EventBroadcaster, bool) {
			broadcaster := &mockBroadcaster{
				EventBroadcaster: events.NewBroadcaster(&events.EventSinkImpl{Interface: clientset.EventsV1()}),
				rec:              rec,
			}
			return record.NewBroadcaster(), broadcaster, true
		},
	}
	t.Cleanup(func() { p.Stop(t.Context()) })

	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "configmap", Namespace: "default"}}
	r := p.GetEventRecorder("test")

	require.NotPanics(t, func() {
		r.AnnotatedEventf(configMap, nil, map[string]string{"key": "value"}, corev1.EventTypeNormal, "reason", "action", "note")
	})
	require.Zero(t, rec.eventfCalls)

	r.Eventf(configMap, nil, corev1.EventTypeNormal, "reason", "action", "note")
	require.Equal(t, 1, rec.eventfCalls)
}
