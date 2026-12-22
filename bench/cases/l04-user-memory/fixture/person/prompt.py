"""Build the personalization header for a customer's prompt."""


def header(user, facts):
    """One line naming the customer, then their stored facts."""
    lines = ["You are assisting " + user["display_name"] + "."]
    for fact in facts:
        lines.append("- " + fact)
    return "\n".join(lines)
