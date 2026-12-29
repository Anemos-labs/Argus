from dataclasses import dataclass


@dataclass(frozen=True)
class Layers:
    organization: dict
    group: dict
    repository: dict
