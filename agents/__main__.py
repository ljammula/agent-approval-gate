import logging
import sys

from agents.cli import main

logging.basicConfig(stream=sys.stderr, level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")
for noisy in ("httpx2", "httpx", "mcp"):
    logging.getLogger(noisy).setLevel(logging.WARNING)
sys.exit(main())
