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


class Strand:
    def __init__(self):
        self.snapshots = [{}]
        self.used_assets = set()
        self.used_versions = set()
        self.results = {}

    def commit(self, key, digest, base, changes):
        previous = self.results.get(key)
        if previous is not None:
            if previous[1] is not None and previous[1] != digest:
                return ("REQUEST_BINDING_MISMATCH", None, None)
            return previous
        if base != len(self.snapshots) - 1:
            self.results[key] = ("NOT_ACCEPTED", digest, None)
            return self.results[key]
        if not changes:
            self.results[key] = ("NOT_ACCEPTED", digest, None)
            return self.results[key]
        current = deepcopy(self.snapshots[-1])
        assets, versions = set(self.used_assets), set(self.used_versions)
        for path, value in changes.items():
            old = current.get(path)
            if value is None:
                if old is None:
                    raise ValueError("fixture deletes absent path")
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
        self.used_assets, self.used_versions = assets, versions
        self.snapshots.append(current)
        self.results[key] = ("ACCEPTED", digest, len(self.snapshots)-1)
        return self.results[key]

    def resolve(self, key):
        return self.results.setdefault(key, ("NOT_ACCEPTED", None, None))

    def result(self, key):
        return self.results.get(key, ("UNKNOWN", None, None))

    def manifest(self, sequence):
        return {p: (v.asset, v.version, sha256(v.data).hexdigest(), len(v.data))
                for p, v in self.snapshots[sequence].items()}
