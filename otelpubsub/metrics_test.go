package otelpubsub

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// metricReader collects everything every observer in this package records. The
// instruments come from the global meter provider, so TestMain installs it once
// before any test runs; tests isolate themselves by using a unique service name,
// which is the name of the meter scope.
var metricReader = sdkmetric.NewManualReader()

var serviceSeq atomic.Int64

// uniqueService returns a service name no other test or repeated run has used,
// because the SDK keeps accumulating values for a name across -count runs.
func uniqueService(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%s-%d", t.Name(), serviceSeq.Add(1))
}

func TestMain(m *testing.M) {
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(metricReader)))
	os.Exit(m.Run())
}

// otelValue returns the summed value of the named OpenTelemetry instrument for
// one service and topic, and whether any data point exists for it.
func otelValue(t *testing.T, service, instrument, topic string) (int64, bool) {
	t.Helper()

	var collected metricdata.ResourceMetrics
	require.NoError(t, metricReader.Collect(context.Background(), &collected))

	for _, scope := range collected.ScopeMetrics {
		if scope.Scope.Name != service {
			continue
		}
		for _, m := range scope.Metrics {
			if m.Name != instrument {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok, "%s should be a sum", instrument)
			for _, point := range sum.DataPoints {
				if got, present := point.Attributes.Value("topic"); present && got.AsString() == topic {
					return point.Value, true
				}
			}
		}
	}
	return 0, false
}

// promValue returns the value of a Prometheus counter series for a topic, and
// whether the registry holds the counter family at all.
func promValue(t *testing.T, registry *prometheus.Registry, family, topic string) (float64, bool) {
	t.Helper()

	families, err := registry.Gather()
	require.NoError(t, err)
	for _, f := range families {
		if f.GetName() != family {
			continue
		}
		for _, m := range f.GetMetric() {
			if hasLabel(m, "topic", topic) {
				return m.GetCounter().GetValue(), true
			}
		}
		return 0, true
	}
	return 0, false
}

func hasLabel(m *dto.Metric, name, value string) bool {
	for _, l := range m.GetLabel() {
		if l.GetName() == name && l.GetValue() == value {
			return true
		}
	}
	return false
}

func TestObserver_OnPublish_CountsEachMessageInBothBackends(t *testing.T) {
	t.Parallel()
	svc := uniqueService(t)
	registry := prometheus.NewRegistry()
	obs := NewObserver(WithServiceName(svc), WithPrometheusRegistry(registry))

	for range 3 {
		obs.OnPublish("a", "msg")
	}
	obs.OnPublish("b", "msg")

	got, _ := otelValue(t, svc, "pubsub.messages.published", "a")
	assert.Equal(t, int64(3), got)
	got, _ = otelValue(t, svc, "pubsub.messages.published", "b")
	assert.Equal(t, int64(1), got)

	prom, _ := promValue(t, registry, "pubsub_messages_published_total", "a")
	assert.InDelta(t, 3, prom, 0)
	prom, _ = promValue(t, registry, "pubsub_messages_published_total", "b")
	assert.InDelta(t, 1, prom, 0)
}

func TestObserver_OnDrop_CountsInOpenTelemetryOnly(t *testing.T) {
	t.Parallel()
	svc := uniqueService(t)
	registry := prometheus.NewRegistry()
	obs := NewObserver(WithServiceName(svc), WithPrometheusRegistry(registry))

	for range 3 {
		obs.OnDrop("a", "msg")
	}

	got, _ := otelValue(t, svc, "pubsub.messages.dropped", "a")
	assert.Equal(t, int64(3), got)

	// There is no Prometheus drop counter: the three registered families are
	// publish, subscribe and unsubscribe.
	families, err := registry.Gather()
	require.NoError(t, err)
	assert.Empty(t, families, "no Prometheus series exist until something is published or (un)subscribed")
}

func TestObserver_SubscribeAndUnsubscribe_TrackActiveSubscriptions(t *testing.T) {
	t.Parallel()
	svc := uniqueService(t)
	registry := prometheus.NewRegistry()
	obs := NewObserver(WithServiceName(svc), WithPrometheusRegistry(registry))

	for range 3 {
		obs.OnSubscribe("a")
	}
	obs.OnUnsubscribe("a")

	active, _ := otelValue(t, svc, "pubsub.subscriptions.active", "a")
	assert.Equal(t, int64(2), active, "three subscribes and one unsubscribe leave two active")

	subs, found := promValue(t, registry, "pubsub_subscriptions_total", "a")
	require.True(t, found, "the subscribe counter is registered with the supplied registry")
	assert.InDelta(t, 3, subs, 0)

	unsubs, found := promValue(t, registry, "pubsub_unsubscriptions_total", "a")
	require.True(t, found, "the unsubscribe counter is registered with the supplied registry")
	assert.InDelta(t, 1, unsubs, 0, "Prometheus counts unsubscriptions up; only OpenTelemetry nets them off")
}

func TestObserver_WithServiceName_NamesTheMeterScope(t *testing.T) {
	t.Parallel()
	svc := uniqueService(t)

	NewObserver(WithServiceName(svc), WithPrometheusRegistry(prometheus.NewRegistry())).OnPublish("a", "msg")

	_, found := otelValue(t, svc, "pubsub.messages.published", "a")
	assert.True(t, found)
}

func TestObserver_DefaultServiceName_IsPubsub(t *testing.T) {
	t.Parallel()
	topic := uniqueService(t) // the scope is the shared default, so isolate by topic

	NewObserver(WithPrometheusRegistry(prometheus.NewRegistry())).OnPublish(topic, "msg")

	_, found := otelValue(t, "pubsub", "pubsub.messages.published", topic)
	assert.True(t, found)
}

func TestObserver_SharedRegistry_ObserversAccumulateOnOneSeries(t *testing.T) {
	t.Parallel()
	registry := prometheus.NewRegistry()
	first := NewObserver(WithServiceName("test-shared-1"), WithPrometheusRegistry(registry))
	second := NewObserver(WithServiceName("test-shared-2"), WithPrometheusRegistry(registry))

	first.OnPublish("a", "msg")
	second.OnPublish("a", "msg")
	second.OnSubscribe("a")
	first.OnSubscribe("a")
	first.OnUnsubscribe("a")
	second.OnUnsubscribe("a")

	published, _ := promValue(t, registry, "pubsub_messages_published_total", "a")
	assert.InDelta(t, 2, published, 0)
	subscribed, _ := promValue(t, registry, "pubsub_subscriptions_total", "a")
	assert.InDelta(t, 2, subscribed, 0)
	unsubscribed, _ := promValue(t, registry, "pubsub_unsubscriptions_total", "a")
	assert.InDelta(t, 2, unsubscribed, 0)
}

// descriptorOnlyCollector claims a metric name without being a CounterVec.
type descriptorOnlyCollector struct{ desc *prometheus.Desc }

func (c descriptorOnlyCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }
func (descriptorOnlyCollector) Collect(chan<- prometheus.Metric)      {}

// A counter registered under the same name but with another collector type is
// not reusable, so the observer keeps its own unregistered counter and still
// works.
func TestRegisterOrReuseCounter_ConflictingCollector_ReturnsTheNewCounter(t *testing.T) {
	t.Parallel()
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(descriptorOnlyCollector{
		desc: prometheus.NewDesc("clash_total", "h", []string{"topic"}, nil),
	}))
	fresh := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "clash_total", Help: "h"}, []string{"topic"})

	assert.Same(t, fresh, registerOrReuseCounter(registry, fresh))
}
