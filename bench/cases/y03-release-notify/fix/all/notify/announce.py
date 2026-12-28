import shlex
import subprocess

from .release import load_release, message


class NotifyError(RuntimeError):
    pass


def announce(body, settings):
    line = message(load_release(body))
    try:
        result = subprocess.run([*shlex.split(settings.command), line], capture_output=True, text=True)
    except OSError as error:
        raise NotifyError("the program cannot be run") from error
    if result.returncode != 0:
        raise NotifyError(f"the program failed with status {result.returncode}")
    return result.stdout
