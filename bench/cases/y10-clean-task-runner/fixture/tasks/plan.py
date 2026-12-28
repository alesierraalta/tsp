from .load import TaskError


def plan(tasks, name):
    order, open_names = [], []

    def visit(current):
        if current in order:
            return
        if current not in tasks:
            raise TaskError(f"unknown task: {current}")
        if current in open_names:
            raise TaskError(f"cycle at {current}")
        open_names.append(current)
        for need in tasks[current].get("needs", []):
            visit(need)
        open_names.pop()
        order.append(current)

    visit(name)
    return order
