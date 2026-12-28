import json


class TaskError(ValueError):
    pass


def load_tasks(text):
    try:
        data = json.loads(text)
    except ValueError as error:
        raise TaskError("tasks.json is not JSON") from error
    if not isinstance(data, dict):
        raise TaskError("tasks.json must be an object")
    for name, task in data.items():
        if not isinstance(task, dict) or not isinstance(task.get("run"), str):
            raise TaskError(f"task {name!r} needs a run line")
        needs = task.get("needs", [])
        if not isinstance(needs, list) or not all(isinstance(need, str) for need in needs):
            raise TaskError(f"task {name!r}: needs is a list of names")
    return data
