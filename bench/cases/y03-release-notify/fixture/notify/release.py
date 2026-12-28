import json
from dataclasses import dataclass


class ReleaseError(ValueError):
    pass


@dataclass(frozen=True)
class Release:
    tag: str
    title: str


def load_release(body):
    try:
        data = json.loads(body)
        tag, title = data["tag"], data["title"]
    except (ValueError, KeyError, TypeError) as error:
        raise ReleaseError("not a release") from error
    for value in (tag, title):
        if not isinstance(value, str) or not 0 < len(value) <= 200 or not _plain(value):
            raise ReleaseError("tag and title must be text")
    return Release(tag, title)


def _plain(value):
    return "\0" not in value and not any("\ud800" <= char <= "\udfff" for char in value)


def message(release):
    if release.title == release.tag:
        return release.tag
    return f"{release.tag}: {release.title}"
