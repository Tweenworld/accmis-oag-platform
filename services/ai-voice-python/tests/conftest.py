import sys
from pathlib import Path

# Allow `pytest services/ai-voice-python/tests` from the repository root: the service modules are
# top-level, not a package, so the service directory must precede site-packages on sys.path.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
