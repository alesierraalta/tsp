def render_line(ticket):
    return f"#{ticket.number} [{ticket.status}] {ticket.subject}"
