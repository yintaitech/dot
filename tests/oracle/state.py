"""Independent E0 legal-submission fixture model, not Dot runtime.

A fixture supplies an independently established full input binding (64 lowercase
hex), symbolic object IDs and exact Message/Context argument bytes. This model
checks admissible fixture state, not the descriptor encoder, real authorization,
transport, SQL or crash recovery. Invalid fixture inputs raise ValueError and
publish no state or terminal. Only resolve may publish an unbound barrier.
"""
from dataclasses import dataclass
from hashlib import sha256
import re


# Unicode 15.1 White_Space, not Python's broader str.isspace().
WHITE_SPACE = frozenset(
    range(0x09, 0x0E)
) | frozenset([0x20, 0x85, 0xA0, 0x1680, *range(0x2000, 0x200B),
              0x2028, 0x2029, 0x202F, 0x205F, 0x3000])


@dataclass(frozen=True)
class Metadata:
    message: bytes
    context: bytes | None = None


@dataclass(frozen=True)
class Version:
    asset: str
    version: str
    data: bytes


@dataclass(frozen=True)
class Deleted:
    version: str


def _text(value, limit):
    if not isinstance(value, bytes) or len(value) > limit or b"\0" in value:
        raise ValueError("fixture invalid metadata bytes")
    try:
        return value.decode("utf-8", errors="strict")
    except UnicodeDecodeError as exc:
        raise ValueError("fixture invalid metadata UTF-8") from exc


def validate_metadata(metadata, has_changes):
    if metadata is None:
        if has_changes:
            raise ValueError("fixture real changes require Message")
        return
    if not isinstance(metadata, Metadata):
        raise ValueError("fixture requires typed Message/Context")
    message = _text(metadata.message, 4096)
    if not any(ord(ch) not in WHITE_SPACE for ch in message):
        raise ValueError("fixture Message must be nonblank")
    if metadata.context is not None:
        _text(metadata.context, 32768)


def validate_path(path):
    if not isinstance(path, str):
        raise ValueError("fixture path must be text")
    try:
        encoded = path.encode("utf-8", errors="strict")
        parts = path.split("/")
        sizes = [len(p.encode("utf-8")) for p in parts]
    except UnicodeEncodeError as exc:
        raise ValueError("fixture invalid path UTF-8") from exc
    if (not encoded or len(encoded) > 1024 or len(parts) > 32
            or any(n == 0 or n > 255 for n in sizes)
            or any(p in (".", "..") for p in parts)
            or any(ord(ch) < 32 or ord(ch) == 127 or ch == "\\" for ch in path)
            or parts[0] == ".dot"
            or (parts[0] == ".dotignore" and len(parts) != 1)):
        raise ValueError("fixture invalid canonical path")


def manifest_entries(paths):
    files = set(paths)
    dirs = set()
    for path in files:
        validate_path(path)
        parts = path.split("/")
        for i in range(1, len(parts)):
            ancestor = "/".join(parts[:i])
            if ancestor in files:
                raise ValueError("fixture file/ancestor conflict")
            dirs.add(ancestor)
    return len(files) + len(dirs)


def validate_manifest(current):
    if len(current) > 10_000 or manifest_entries(current) > 100_000:
        raise ValueError("fixture managed tree limit exceeded")
    if sum(len(v.data) for v in current.values()) > 256 * 1024 * 1024:
        raise ValueError("fixture live bytes limit exceeded")


class Strand:
    def __init__(self, scope=None):
        self.scope = scope
        self.history = {}
        self.metadata = {}
        self.reasons = {}
        self.snapshots = [{}]
        self.used_assets = set()
        self.used_versions = set()
        self.results = {}

    def _check_scope(self, key):
        if len(key) != 4 or (self.scope is not None and key[:2] != self.scope):
            raise ValueError("fixture key scope mismatch")

    def commit(self, key, digest, base, changes, metadata=None):
        self._check_scope(key)
        if not isinstance(digest, str) or re.fullmatch(r"[0-9a-f]{64}", digest) is None:
            raise ValueError("fixture commit requires valid full input digest")
        # The caller supplies a verified full digest; this state oracle does not
        # recompute the descriptor. Validate legal submission shape before replay.
        validate_metadata(metadata, bool(changes))
        if type(base) is not int or base < 0:
            raise ValueError("fixture invalid base sequence")
        for path in changes:
            validate_path(path)
        previous = self.results.get(key)
        if previous is not None:
            if previous[1] is not None and previous[1] != digest:
                return ("REQUEST_BINDING_MISMATCH", None, None)
            return previous
        if base != len(self.snapshots) - 1:
            self.reasons[key] = "STALE_BASE"
            self.results[key] = ("NOT_ACCEPTED", digest, None)
            return self.results[key]
        if not changes:
            self.reasons[key] = "NO_CHANGES" if metadata is None else "METADATA_ONLY"
            self.results[key] = ("NOT_ACCEPTED", digest, None)
            return self.results[key]

        if len(changes) > 1000:
            raise ValueError("fixture change count limit exceeded")
        if sum(len(v.data) for v in changes.values() if isinstance(v, Version) and isinstance(v.data, bytes)) > 64 * 1024 * 1024:
            raise ValueError("fixture changed bytes limit exceeded")
        if base >= 100_000 or len(self.history) + len(changes) > 1_000_000:
            raise ValueError("fixture history limit exceeded")

        # Stage all candidate effects privately. Frozen Version/Deleted and bytes
        # are immutable, so copying mappings suffices for fixture snapshots.
        current = dict(self.snapshots[-1])
        assets, versions = set(self.used_assets), set(self.used_versions)
        history = dict(self.history)
        sequence = base + 1
        for path, value in changes.items():
            old = current.get(path)
            if isinstance(value, Deleted):
                if old is None:
                    raise ValueError("fixture deletes absent path")
                if value.version in versions:
                    raise ValueError("fixture reuses version")
                versions.add(value.version)
                history[value.version] = (path, old.asset, sequence, None)
                del current[path]
                continue
            if not isinstance(value, Version) or not isinstance(value.data, bytes):
                raise ValueError("fixture requires immutable Version or Deleted")
            if path == ".dotignore" and len(value.data) > 65536:
                raise ValueError("fixture rule bytes limit exceeded")
            if len(value.data) > 16 * 1024 * 1024:
                raise ValueError("fixture asset bytes limit exceeded")
            if value.version in versions:
                raise ValueError("fixture reuses version")
            if old is not None:
                if old.asset != value.asset or old.data == value.data:
                    raise ValueError("fixture invalid modification")
            elif value.asset in assets:
                raise ValueError("fixture resurrects asset")
            versions.add(value.version)
            assets.add(value.asset)
            current[path] = value
            history[value.version] = (path, value.asset, sequence, value.data)

        # Check the FINAL complete tree, not intermediate iteration order.
        # File <-> directory conversion is allowed when final paths are legal.
        validate_manifest(current)
        self.history = history
        self.metadata[sequence] = metadata
        self.used_assets, self.used_versions = assets, versions
        self.snapshots.append(current)
        self.results[key] = ("ACCEPTED", digest, sequence)
        return self.results[key]

    def resolve(self, key):
        self._check_scope(key)
        if key not in self.results:
            self.reasons[key] = "RESOLVED"
        return self.results.setdefault(key, ("NOT_ACCEPTED", None, None))

    def result(self, key):
        self._check_scope(key)
        return self.results.get(key, ("UNKNOWN", None, None))

    def manifest(self, sequence):
        if type(sequence) is not int or not 0 <= sequence < len(self.snapshots):
            raise ValueError("fixture unknown revision sequence")
        return {p: (v.asset, v.version, sha256(v.data).hexdigest(), len(v.data))
                for p, v in self.snapshots[sequence].items()}
