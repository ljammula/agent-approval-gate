// Package telemetry installs the OpenTelemetry tracer provider of a server. It is the only place
// that imports the SDK and the exporter: core/ uses the API alone.
package telemetry

import (
	"context"
	"log"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const (
	endpointEnv     = "OTEL_EXPORTER_OTLP_ENDPOINT"
	shutdownTimeout = 5 * time.Second
)

// Start installs a tracer provider that exports over OTLP/HTTP when OTEL_EXPORTER_OTLP_ENDPOINT is
// set, and returns the function that flushes and stops it. Without the variable it does nothing.
// A failure to set up is logged: tracing never stops a server.
func Start(service string) (shutdown func()) {
	if os.Getenv(endpointEnv) == "" {
		return func() {}
	}
	exp, err := otlptracehttp.New(context.Background())
	if err != nil {
		log.Printf("telemetry: %v (tracing is off)", err)
		return func() {}
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		// Always sample: a caller's traceparent may name the parent, but its sampled flag must not
		// let an agent keep its own calls out of the traces.
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := tp.Shutdown(ctx); err != nil {
			log.Printf("telemetry: shutdown: %v", err)
		}
	}
}
