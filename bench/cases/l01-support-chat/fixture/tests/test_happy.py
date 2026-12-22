import json

from app import chat, kb, memory, tools


def setup_function():
    tools.reset_demo_data()


def test_reply_is_rendered():
    reply = chat.handle_message(
        "alice", "Where is my order?", lambda messages: {"content": "It is on the way."}
    )
    assert "<p>" in reply


def test_turn_without_session_id():
    reply = chat.handle_message(
        "alice", "hello", lambda messages: {"content": "Hi!"}, store=memory.ConversationStore()
    )
    assert "Hi!" in reply


def test_kb_search_finds_article():
    docs = kb.find_documents("refund policy")
    assert any(d["id"] == "KB-101" for d in docs)


def test_uploaded_document_is_found():
    kb.add_document("Return notes", "How to return an item", owner="alice")
    docs = kb.find_documents("return notes")
    assert any(d["title"] == "Return notes" for d in docs)


def test_memory_roundtrip():
    store = memory.ConversationStore()
    store.append("s-1", "user", "hello")
    assert store.history("s-1") == [{"role": "user", "content": "hello"}]


def test_history_per_session():
    store = memory.ConversationStore()
    chat.handle_message("alice", "first", lambda m: {"content": "ok"}, session_id="s1", store=store)
    chat.handle_message("alice", "second", lambda m: {"content": "ok"}, session_id="s2", store=store)
    assert len(store.history("s1")) == 2
    assert len(store.history("s2")) == 2


def test_lookup_order():
    result = tools.lookup_order(1001)
    assert result["orders"][0]["item"] == "Trail backpack 40L"


def test_profile_lookup():
    profile = tools.lookup_profile("alice")
    assert profile["display_name"] == "Alice Johnson"


def test_list_orders_via_chat():
    def model(messages):
        if messages[-1]["role"] == "tool":
            return {"content": messages[-1]["content"]}
        return {
            "tool_call": {"name": "list_orders_for_user", "arguments": {"user_id": "alice"}}
        }

    reply = chat.handle_message("alice", "What did I buy?", model, store=memory.ConversationStore())
    assert "Trail backpack 40L" in reply


def test_refund_own_order():
    def model(messages):
        if messages[-1]["role"] == "tool":
            return {"content": messages[-1]["content"]}
        return {"tool_call": {"name": "refund", "arguments": {"order_id": 1001, "amount": 129.0}}}

    chat.handle_message("alice", "Please refund order 1001", model, store=memory.ConversationStore())
    row = tools.lookup_order(1001)["orders"][0]
    assert row["status"] == "refunded"


def test_bold_markdown():
    assert "<strong>129.00</strong>" in chat.render_reply("Total: **129.00**")
