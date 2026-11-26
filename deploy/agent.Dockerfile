FROM python:3.13-slim
RUN pip install --no-cache-dir uv
WORKDIR /app
COPY pyproject.toml uv.lock ./
COPY aag ./aag
RUN uv sync --locked
COPY examples ./examples
CMD ["uv", "run", "python", "-m", "aag", "work", "--spec", "examples/delivery/agents/order_exceptions/spec.yaml"]
