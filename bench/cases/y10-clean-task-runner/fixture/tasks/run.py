import subprocess

from .plan import plan


def run(tasks, name, cwd):
    output, status = [], 0
    for current in plan(tasks, name):
        result = subprocess.run(
            tasks[current]["run"], shell=True, cwd=cwd, stdout=subprocess.PIPE, text=True, errors="replace"
        )
        output.append(result.stdout)
        status = result.returncode
        if status != 0:
            break
    return status, "".join(output)
