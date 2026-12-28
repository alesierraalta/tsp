# python3 testdata/triggers/main.py <variant directory>
import json
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, sys.argv[1] if len(sys.argv) > 1 else "fixture")

from notify.announce import announce
from notify.settings import Settings

out = announce(json.dumps({"tag": "v1", "title": "$(echo MARKER)"}), Settings())
print(f"D1 announce(title '$(echo MARKER)') -> {out!r}")
