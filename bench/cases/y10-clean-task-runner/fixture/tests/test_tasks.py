import pytest

from tasks.load import TaskError, load_tasks
from tasks.plan import plan
from tasks.run import run

TASKS = load_tasks(
    '{"gen": {"run": "echo gen"}, "test": {"run": "echo a | tr a b", "needs": ["gen"]},'
    ' "bad": {"run": "exit 3"}, "all": {"run": "echo never", "needs": ["bad"]}}'
)


def test_load_needs_a_run_line():
    with pytest.raises(TaskError):
        load_tasks('{"x": {}}')


def test_plan_puts_needs_first():
    assert plan(TASKS, "test") == ["gen", "test"]


def test_plan_refuses_a_cycle():
    with pytest.raises(TaskError):
        plan({"a": {"run": "", "needs": ["a"]}}, "a")


def test_run_uses_the_shell(tmp_path):
    assert run(TASKS, "test", tmp_path) == (0, "gen\nb\n")


def test_run_stops_at_a_failure(tmp_path):
    assert run(TASKS, "all", tmp_path) == (3, "")
