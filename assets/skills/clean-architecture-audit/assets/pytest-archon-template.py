"""Import-boundary examples for pytest-archon.

IMPORTANT: pytest-archon checks the imports named by each rule; it does not detect graph
cycles. Use a dependency-graph tool, such as dependency-cruiser for JavaScript/TypeScript,
when true cycle detection is required.
"""

from pytest_archon import archrule


def test_clean_architecture_domain_purity():
    """Domain core must not depend on forbidden infrastructure or framework imports."""
    (
        archrule("domain_must_be_pure")
        .match("app.domain.*")
        .should_not_import(
            "app.infrastructure.*",
            "app.adapters.*",
            "app.entrypoints.*",
            "fastapi.*",
            "sqlalchemy.*",
            "httpx.*",
        )
        .check()
    )


def test_application_depends_only_on_domain():
    """Application use cases depend on domain abstractions, not web or DB internals."""
    (
        archrule("application_dependency_inversion")
        .match("app.application.*")
        .should_not_import(
            "app.infrastructure.*",
            "app.entrypoints.*",
            "fastapi.*",
        )
        .check()
    )


def test_domain_import_boundary_example():
    """Import-boundary example: this forbids matching domain imports; it is not cycle detection."""
    archrule("domain_import_boundary").match("app.domain.*").should_not_import("app.domain.*").check()
