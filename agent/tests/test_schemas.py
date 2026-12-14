from typing import get_args

import pytest
from pydantic import ValidationError

from app.schemas import (
    PARTICIPATION_TYPES,
    AgentCandidatePlanInput,
    AgentRawIntent,
    AgentResolveDocumentResponse,
    AgentSecurity,
    AgentStatus,
    EvidenceSpan,
    ParticipationType,
)


def test_raw_intent_rejects_invalid_direction():
    with pytest.raises(ValidationError):
        _raw_intent(direction="BUY")


def test_raw_intent_rejects_invalid_confidence():
    with pytest.raises(ValidationError):
        _raw_intent(confidence=1.5)


def test_raw_intent_participation_type_defaults_to_unlabelled_and_rejects_unknown():
    assert _raw_intent().participation_type == ""
    assert _raw_intent(participation_type="HOLD").participation_type == "HOLD"
    with pytest.raises(ValidationError):
        _raw_intent(participation_type="hold")
    with pytest.raises(ValidationError):
        _raw_intent(participation_type="LONG")


def test_participation_types_match_the_schema_literal():
    assert set(get_args(ParticipationType)) == {"", *PARTICIPATION_TYPES}


def test_candidate_input_carries_participation_type():
    item = AgentCandidatePlanInput(
        **_raw_intent(participation_type="BUY").model_dump(),
        security=AgentSecurity(ts_code="300502.SZ", symbol="300502", name="新易盛", asset_type="STOCK", market="SZ"),
    )

    assert item.participation_type == "BUY"


def test_candidate_input_rejects_invalid_ts_code():
    with pytest.raises(ValidationError):
        AgentCandidatePlanInput(
            **_raw_intent().model_dump(),
            security=AgentSecurity(
                ts_code="CPO板块.SZ",
                symbol="CPO板块",
                name="CPO板块",
                asset_type="STOCK",
                market="SZ",
            ),
        )


def test_candidate_input_accepts_eastmoney_sector():
    item = AgentCandidatePlanInput(
        **_raw_intent(raw_symbol="CPO板块").model_dump(),
        security=AgentSecurity(
            ts_code="BK1128.DC",
            symbol="BK1128",
            name="CPO概念",
            asset_type="SECTOR",
            market="DC",
        ),
    )

    assert item.security.asset_type == "SECTOR"


def test_candidate_input_accepts_hong_kong_stock():
    item = AgentCandidatePlanInput(
        **_raw_intent(raw_symbol="腾讯控股").model_dump(),
        security=AgentSecurity(
            ts_code="00700.HK",
            symbol="00700",
            name="腾讯控股",
            asset_type="HK_STOCK",
            market="HK",
        ),
    )

    assert item.security.market == "HK"
    with pytest.raises(ValidationError):
        AgentSecurity(ts_code="0700.HK", symbol="0700", name="腾讯控股", asset_type="HK_STOCK", market="HK")


def test_successful_response_requires_output():
    with pytest.raises(ValidationError):
        AgentResolveDocumentResponse(agent_version="test", status=AgentStatus.resolved)


def _raw_intent(**overrides):
    values = {
        "intent_id": "intent-1",
        "raw_symbol": "新易盛",
        "direction": "LONG",
        "reference_price": 88.8,
        "reference_price_note": "explicit_price_mention",
        "thesis": "source text supports recommendation",
        "evidence": [EvidenceSpan(chunk_index=0, text="source evidence")],
        "risks": ["volatility"],
        "confidence": 0.8,
    }
    values.update(overrides)
    return AgentRawIntent(**values)
