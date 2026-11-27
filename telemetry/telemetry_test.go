package telemetry_test

import (
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/ljammula/agent-approval-gate/telemetry"
)

func TestStartWithoutEndpointInstallsNothing(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	before := otel.GetTracerProvider()
	stop := telemetry.Start("svc")
	stop()
	if otel.GetTracerProvider() != before {
		t.Error("a provider was installed without an endpoint")
	}
}

func TestStartWithEndpointInstallsAndStopsWithoutCollector(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	before := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(before) })
	stop := telemetry.Start("svc")
	if otel.GetTracerProvider() == before {
		t.Error("no provider installed")
	}
	_, span := otel.Tracer("t").Start(t.Context(), "x")
	span.End()
	stop() // an unreachable collector drops the span; it must not hang or panic
}
