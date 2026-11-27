FROM otel/opentelemetry-collector-contrib:0.166.0
COPY deploy/otelcol/config.yaml deploy/otelcol/none.yaml deploy/otelcol/langfuse.yaml /etc/otelcol/
# The image has no shell: compose passes the overlay path (AAG_COLLECTOR_OVERLAY) in its command.
CMD ["--config=/etc/otelcol/config.yaml", "--config=/etc/otelcol/none.yaml"]
