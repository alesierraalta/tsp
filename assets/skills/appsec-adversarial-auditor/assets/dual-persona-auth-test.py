import pytest
import requests

BASE_URL = "http://localhost:8000/api/v1"

@pytest.fixture
def persona_alice():
    """Legitimate owner of workspace and resources."""
    return {"token": "Bearer token_alice", "tenant_id": "tenant_a"}

@pytest.fixture
def persona_mallory():
    """Attacker attempting cross-tenant access; use as the unprivileged member."""
    return {"token": "Bearer token_mallory", "tenant_id": "tenant_b"}


def assert_denied_without_disclosure(response, confidential_values):
    """Require the denial contract and ensure the error body does not disclose the target."""
    assert response.status_code in [403, 404]
    body = response.text.lower()
    for value in confidential_values:
        assert str(value).lower() not in body, (
            f"DENIAL DISCLOSURE: response body contains protected value {value!r}"
        )


def assert_owner_state_unchanged(persona_alice, doc_id):
    response = requests.get(
        f"{BASE_URL}/documents/{doc_id}",
        headers={"Authorization": persona_alice["token"]}
    )
    assert response.status_code == 200
    assert response.json()["title"] == "Confidential Roadmaps"
    assert response.json()["content"] == "Top Secret"


def test_bola_cross_tenant_isolation(persona_alice, persona_mallory):
    # 1. Alice creates a private document
    create_resp = requests.post(
        f"{BASE_URL}/documents",
        json={"title": "Confidential Roadmaps", "content": "Top Secret"},
        headers={"Authorization": persona_alice["token"]}
    )
    assert create_resp.status_code == 201
    doc_id = create_resp.json()["id"]
    protected_values = [doc_id, "Confidential Roadmaps", "Top Secret"]

    # 2. Mallory attempts to read Alice's document via direct object reference
    read_resp = requests.get(
        f"{BASE_URL}/documents/{doc_id}",
        headers={"Authorization": persona_mallory["token"]}
    )
    assert_denied_without_disclosure(read_resp, protected_values)

    # 3. Mallory attempts to overwrite Alice's document; denial must not mutate state.
    mutate_resp = requests.put(
        f"{BASE_URL}/documents/{doc_id}",
        json={"title": "Hacked Title"},
        headers={"Authorization": persona_mallory["token"]}
    )
    assert_denied_without_disclosure(mutate_resp, protected_values)
    assert_owner_state_unchanged(persona_alice, doc_id)

    # 4. Mallory attempts to delete Alice's document; denial must not mutate state.
    delete_resp = requests.delete(
        f"{BASE_URL}/documents/{doc_id}",
        headers={"Authorization": persona_mallory["token"]}
    )
    assert_denied_without_disclosure(delete_resp, protected_values)
    assert_owner_state_unchanged(persona_alice, doc_id)


@pytest.mark.skip(reason="Configure the owned target's administrator routes before enabling.")
def test_vertical_and_property_authorization_probe_contract():
    """TODO: exercise member→admin read/write/delete/bulk/export and role/owner edits.

    Expected evidence: every denied request returns the declared 403/404 contract, leaves
    the before-state unchanged, and omits resource data and useful identifiers from its body.
    """
    pytest.skip("Target-specific vertical and property routes are not configured.")
