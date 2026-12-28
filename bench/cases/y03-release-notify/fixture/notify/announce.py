import subprocess

from .release import load_release, message


class NotifyError(RuntimeError):
    pass


def announce(body, settings):
    line = message(load_release(body))
    result = subprocess.run(f'{settings.command} "{line}"', shell=True, capture_output=True, text=True)
    if result.returncode != 0:
        raise NotifyError(f"the program failed with status {result.returncode}")
    return result.stdout
