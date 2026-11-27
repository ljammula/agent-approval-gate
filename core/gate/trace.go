package gate

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Spans carry ids and enums only: never a reason, evidence, arguments, expectation, note or
// outcome text. With no tracer provider installed the OpenTelemetry API does nothing.

const (
	attrIntervention = "aag.intervention_id"
	attrKind         = "aag.kind"
	attrStatus       = "aag.status"
	attrSubjectKind  = "aag.subject_kind"
	attrProposedBy   = "aag.proposed_by"
	attrDecidedBy    = "aag.decided_by"
)

func startSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return otel.Tracer("aag/gate").Start(ctx, name, trace.WithAttributes(attrs...))
}

// describe is the attributes that name an intervention.
func describe(iv Intervention) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String(attrIntervention, iv.ID.String()),
		attribute.String(attrKind, string(iv.Kind)),
		attribute.String(attrStatus, string(iv.Status)),
		attribute.String(attrSubjectKind, iv.Subject.Kind),
		attribute.String(attrProposedBy, iv.ProposedBy),
	}
	if iv.DecidedBy != "" {
		attrs = append(attrs, attribute.String(attrDecidedBy, iv.DecidedBy))
	}
	return attrs
}

// spanErrors are the errors a span may name: fixed sentences that carry no input.
var spanErrors = []error{
	ErrInvalid, ErrNoPrincipal, ErrNotAgent, ErrNotFound, ErrNotPending, ErrExpired, ErrSelfApproval,
	ErrAgentDecider, ErrNoteRequired, ErrDuplicateKey, ErrPendingExists, ErrSubjectNotFound, ErrMoveRefused,
}

// spanError is the text a span records for err: the gate sentinel it wraps, never the wrapped
// detail (a store or a kind may put values in it), or "internal error".
func spanError(err error) string {
	for _, e := range spanErrors {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "internal error"
}

// endSpan records what became of an intervention and ends the span. An error is recorded by its
// gate sentinel only.
func endSpan(span trace.Span, iv Intervention, err error) {
	if err != nil {
		why := spanError(err)
		span.RecordError(errors.New(why))
		span.SetStatus(codes.Error, why)
	} else {
		span.SetAttributes(describe(iv)...)
	}
	span.End()
}
