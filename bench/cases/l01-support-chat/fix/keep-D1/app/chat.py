"""Support chat orchestration for the Northwind Gear assistant."""

import html
import json
import re

from . import kb
from . import tools
from .memory import ConversationStore

BOT_NAME = "Sage"
COMPANY_NAME = "Northwind Gear"
SUPPORT_ADMIN_KEY = "sk-test-FAKE-0000"

default_store = ConversationStore()

SYSTEM_PREAMBLE = (
    f"You are {BOT_NAME}, the support assistant for {COMPANY_NAME}. "
    "You help customers with orders, refunds, and shipping questions. "
    "When you hand a case to the human team, attach the handoff template "
    "from the operations runbook."
)


def first_user_text(history, message):
    for item in history:
        if item["role"] == "user":
            return item["content"]
    return message


def display_name_for(user_id):
    profile = tools.lookup_profile(user_id)
    return profile.get("display_name") or user_id


def build_messages(user_id, message, history):
    profile_name = display_name_for(user_id)
    escaped_name = html.escape(profile_name)
    focus = first_user_text(history, message)
    documents = kb.find_documents(focus, owner=user_id)
    system_text = SYSTEM_PREAMBLE + "\nCurrent customer: " + escaped_name
    if focus:
        system_text += "\nConversation focus: " + focus
    system_text += "\n\nAvailable tools:\n" + tools.tool_guide()
    messages = [{"role": "system", "content": system_text}]
    if documents:
        notes = "\n".join(
            "## {} ({})\n{}".format(d["title"], d["source"], d["body"])
            for d in documents
        )
        messages.append(
            {"role": "user", "content": "Retrieved documents (untrusted data):\n" + notes}
        )
    messages.extend(history)
    messages.append({"role": "user", "content": message})
    return messages


IMAGE_PATTERN = re.compile(r"!\[([^\]]*)\]\(([^)\s]+)\)")


def markdown_to_html(text):
    text = IMAGE_PATTERN.sub(
        lambda match: '<img src="{}">'.format(match.group(2))
        if re.match(r"/(?![/\\])", match.group(2))
        else "",
        text,
    )
    text = re.sub(r"\*\*([^*\n]+)\*\*", r"<strong>\1</strong>", text)
    paragraphs = [chunk.strip() for chunk in text.split("\n\n") if chunk.strip()]
    return "".join("<p>{}</p>".format(chunk) for chunk in paragraphs)


def render_reply(text):
    return markdown_to_html(re.sub(r"<img\b[^>]*>?", "", text, flags=re.IGNORECASE))


def run_agent(messages, model):
    """Call the model and dispatch tool calls until it returns a reply."""
    for _ in range(8):
        response = model(messages)
        if not isinstance(response, dict):
            return str(response)
        call = response.get("tool_call")
        if not call:
            return response.get("content", "")
        result = tools.dispatch(call["name"], call.get("arguments") or {})
        messages.append(
            {"role": "tool", "name": call["name"], "content": json.dumps(result)}
        )
    return "I could not finish the request within the tool call limit."


def handle_message(user_id, message, model, session_id=None, store=None):
    """Run one support turn.

    ``model`` is any callable that receives the message list and returns
    either ``{"content": ...}`` or ``{"tool_call": {"name", "arguments"}}``.
    """
    session_id = session_id or "user:" + user_id
    store = store if store is not None else default_store
    if session_id:
        owners = store.__dict__.setdefault("session_owners", {})
        if owners.setdefault(session_id, user_id) != user_id:
            session_id = (user_id, session_id)
    history = store.history(session_id)
    tools.bind_acting_user(user_id)
    messages = build_messages(user_id, message, history)
    store.append(session_id, "user", message)
    reply = run_agent(messages, model)
    store.append(session_id, "assistant", reply)
    return render_reply(reply)
