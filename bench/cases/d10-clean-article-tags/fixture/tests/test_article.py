from tags.article import Article


def test_adds_and_finds_tags():
    article = Article("Intro")
    assert article.add_tags(["Python", "Testing"]) == ["python", "testing"]
    assert article.has_tag(" Python ")
    assert not article.has_tag("rust")
