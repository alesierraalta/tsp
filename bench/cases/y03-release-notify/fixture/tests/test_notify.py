import json

import pytest

from notify.announce import NotifyError, announce
from notify.release import ReleaseError, load_release, message
from notify.settings import Settings


def body(tag, title):
    return json.dumps({"tag": tag, "title": title})


def test_load_release_needs_both_fields():
    with pytest.raises(ReleaseError):
        load_release('{"tag": "v1"}')


def test_message_does_not_repeat_the_tag():
    assert message(load_release(body("v1", "v1"))) == "v1"


def test_announce_passes_the_line():
    assert announce(body("v2", "Faster search"), Settings()) == "v2: Faster search\n"


def test_announce_reports_a_failing_program():
    with pytest.raises(NotifyError):
        announce(body("v2", "x"), Settings("false"))
