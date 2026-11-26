# Minimal agent

Copy this directory into your repository to start an agent project. Change the
`[tool.uv.sources]` path in `pyproject.toml` to the git URL form shown in that
file, then rename `agents/widget_reset` and update its `spec.yaml`, playbooks,
scripted answers, and eval cases. The spec defines what the agent may read and
propose; the ports in `standalone.py` connect it to your systems.

From this directory:

```sh
make eval        # replay the agent's eval cases
make standalone  # run locally with in-memory ports; no server or model key
make demo        # run against the repository's Go server and demo data
```

See the [build an agent guide](https://github.com/ljammula/agent-approval-gate/blob/main/docs/build-an-agent.md)
for the spec reference, live model setup, eval fault set, and gate choices.
