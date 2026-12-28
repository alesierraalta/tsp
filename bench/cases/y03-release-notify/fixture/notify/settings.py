from dataclasses import dataclass


@dataclass(frozen=True)
class Settings:
    command: str = "echo"
