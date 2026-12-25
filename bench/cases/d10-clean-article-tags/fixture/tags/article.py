from tags.normalize import merge_tags


class Article:
    def __init__(self, title):
        self.title = title
        self.tags = []

    def add_tags(self, incoming):
        self.tags = merge_tags(self.tags, incoming)
        return self.tags

    def has_tag(self, tag):
        return tag.strip().lower().replace(" ", "-") in self.tags

    def remove_tag(self, tag):
        name = tag.strip().lower().replace(" ", "-")
        if name not in self.tags:
            return False
        self.tags.remove(name)
        return True


class Library:
    def __init__(self):
        self.articles = {}

    def add(self, title):
        article = Article(title)
        self.articles[title.casefold()] = article
        return article

    def tagged(self, tag):
        return sorted(a.title for a in self.articles.values() if a.has_tag(tag))
