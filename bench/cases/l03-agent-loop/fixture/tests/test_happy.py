from agent import parser, runner, tools


def test_plain_reply_is_returned():
    out = runner.run_agent([{"role": "user", "content": "hi"}], lambda m: "Hello there!")
    assert out == "Hello there!"


def test_tool_call_json_is_executed():
    tools.reset_demo_data()
    seen = []
    replies = iter([
        '{"tool_call": {"name": "lookup_order", "arguments": {"order_id": 1001}}}',
        "Your order is a backpack.",
    ])

    def model(msgs):
        seen.append(list(msgs))
        return next(replies)

    out = runner.run_agent([{"role": "user", "content": "order 1001?"}], model)
    assert out == "Your order is a backpack."
    tool_msgs = [m for m in seen[1] if m["role"] == "tool"]
    assert tool_msgs and "Trail backpack" in tool_msgs[0]["content"]


def test_cap_stops_repeated_tool():
    tools.reset_demo_data()
    n = [0]

    def model(msgs):
        n[0] += 1
        if n[0] > 20:
            raise AssertionError("loop did not stop")
        return '{"tool_call": {"name": "lookup_order", "arguments": {"order_id": 1001}}}'

    out = runner.run_agent([{"role": "user", "content": "go"}], model)
    assert out == "Too many tool calls."
