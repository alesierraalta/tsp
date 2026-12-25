def merge_tags(existing, incoming):
    merged = {}
    for tag in [*existing, *incoming]:
        cleaned = tag.strip().lower().replace(" ", "-")
        if len(cleaned) < 3:
            continue
        merged[cleaned] = merged.get(cleaned, 0) + 1
    ranked = sorted(merged, key=lambda name: (-merged[name], name))
    return ranked[:5]
