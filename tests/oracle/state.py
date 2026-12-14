"""Independent E0 fixture state model, never used by Dot runtime.

Expected states come from explicit fixture actions, not CLI output or SQL rows.
Symbolic identities are assigned by fixture authors. This covers the first
snapshot/transition and terminal-result oracle; later slices bind actual UUIDs
and add wire, permission, recovery and filesystem observers.
"""
from dataclasses import dataclass
from copy import deepcopy
from hashlib import sha256


@dataclass(frozen=True)
class Version:
    asset: str
    version: str
    data: bytes


@dataclass(frozen=True)
class Deleted:
    version: str


class Strand:
    def __init__(self, scope=None):
        self.scope = scope
        self.history = {}  # exact symbolic Version ID -> (path, asset, sequence, bytes or None)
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
        current = deepcopy(self.snapshots[-1])
        assets, versions = set(self.used_assets), set(self.used_versions)
        history = dict(self.history)
        sequence = base + 1
        for path, value in changes.items():
            old = current.get(path)
            if isinstance(value, Deleted) or value is None:
                if old is None:
                    raise ValueError("fixture deletes absent path")
                # Older synthetic tests used None; explicit fixtures supply a tombstone ID.
                version = value.version if isinstance(value, Deleted) else f"tombstone:{sequence}:{old.asset}"
                if version in versions:
                    raise ValueError("fixture reuses version")
                versions.add(version)
                history[version] = (path, old.asset, sequence, None)
                del current[path]
                continue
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
        self.history = history
        self.metadata[sequence] = metadata
        self.used_assets, self.used_versions = assets, versions
        self.snapshots.append(current)
        self.results[key] = ("ACCEPTED", digest, len(self.snapshots)-1)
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
        return {p: (v.asset, v.version, sha256(v.data).hexdigest(), len(v.data))
                for p, v in self.snapshots[sequence].items()}
