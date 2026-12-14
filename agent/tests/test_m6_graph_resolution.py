from app.graph import resolve_document
from app.llm_client import DocumentExtraction
from app.schemas import (
    REQUEST_SCHEMA_VERSION,
    AgentDocument,
    AgentDocumentChunk,
    AgentLimits,
    AgentRawIntent,
    AgentResolveDocumentRequest,
    EvidenceSpan,
)
from app.tools.local_security import SecurityMatch
from app.tools.tushare_tool import TushareSecurityCandidate


def test_m6_graph_outputs_candidate_plan_inputs_from_local_security(monkeypatch):
    class FakeSecurityClient:
        def enabled(self):
            return True

        def lookup(self, raw_symbol):
            return [
                SecurityMatch(
                    ts_code="300502.SZ",
                    symbol="300502",
                    name="Sample",
                    asset_type="STOCK",
                    market="SZ",
                    match_source="direct",
                )
            ]

    monkeypatch.setattr("app.graph.SecurityClient", FakeSecurityClient)

    response = resolve_document(_request("M6 local 300502.SZ"))

    assert response.candidate_plan_inputs[0].security.ts_code == "300502.SZ"
    assert response.debug.tools_used == ["local_security_lookup_tool"]
    assert "resolve_with_local_security" in response.debug.nodes


def test_m6_graph_uses_tushare_candidate_only_after_local_verify(monkeypatch):
    class FakeSecurityClient:
        def enabled(self):
            return True

        def lookup(self, raw_symbol):
            return []

        def verify(self, ts_code, raw_symbol=""):
            return SecurityMatch(
                ts_code=ts_code,
                symbol="300502",
                name="Sample",
                asset_type="STOCK",
                market="SZ",
                match_source="direct",
            )

    class FakeTushareTool:
        def enabled(self):
            return True

        def search(self, raw_symbol):
            return [
                TushareSecurityCandidate(
                    ts_code="300502.SZ",
                    symbol="300502",
                    name="Sample",
                    asset_type="STOCK",
                    market="SZ",
                    list_status="L",
                )
            ]

    monkeypatch.setattr("app.graph.SecurityClient", FakeSecurityClient)
    monkeypatch.setattr("app.graph.OfficialTushareStockBasicTool", FakeTushareTool)

    response = resolve_document(_request("M6 external 300502.SZ"))

    assert response.candidate_plan_inputs[0].security.ts_code == "300502.SZ"
    assert response.debug.tools_used == [
        "local_security_lookup_tool",
        "tushare_stock_basic_tool",
        "local_security_verify_tool",
    ]


def test_m6_graph_rejects_unverified_tushare_candidate(monkeypatch):
    class FakeSecurityClient:
        def enabled(self):
            return True

        def lookup(self, raw_symbol):
            return []

        def verify(self, ts_code, raw_symbol=""):
            return None

    class FakeTushareTool:
        def enabled(self):
            return True

        def search(self, raw_symbol):
            return [
                TushareSecurityCandidate(
                    ts_code="300502.SZ",
                    symbol="300502",
                    name="Sample",
                    asset_type="STOCK",
                    market="SZ",
                    list_status="L",
                )
            ]

    monkeypatch.setattr("app.graph.SecurityClient", FakeSecurityClient)
    monkeypatch.setattr("app.graph.OfficialTushareStockBasicTool", FakeTushareTool)

    response = resolve_document(_request("M6 unverified 300502.SZ"))

    assert response.candidate_plan_inputs == []
    assert any("was not verified locally" in warning for warning in response.warnings)


def test_m6_graph_keeps_participation_type_and_extraction_warnings(monkeypatch):
    class FakeLLMClient:
        def enabled(self):
            return True

        def extract_document(self, text, max_intents, skill):
            intent = AgentRawIntent(
                intent_id="intent-1",
                raw_symbol="300502.SZ",
                direction="LONG",
                reference_price=0,
                reference_price_note="price_missing_in_text",
                thesis="作者今天加仓",
                evidence=[EvidenceSpan(chunk_index=0, text=text)],
                confidence=0.8,
                participation_type="BUY",
            )
            return DocumentExtraction(author="", raw_intents=[intent], warnings=["participation slip"])

    class FakeSecurityClient:
        def enabled(self):
            return True

        def lookup(self, raw_symbol):
            return [SecurityMatch(ts_code="300502.SZ", symbol="300502", name="Sample", asset_type="STOCK", market="SZ", match_source="direct")]

    monkeypatch.setattr("app.graph.LLMClient", FakeLLMClient)
    monkeypatch.setattr("app.graph.SecurityClient", FakeSecurityClient)

    response = resolve_document(_request("M6 加仓 300502.SZ"))

    assert response.raw_intents[0].participation_type == "BUY"
    assert response.candidate_plan_inputs[0].participation_type == "BUY"
    assert "participation slip" in response.warnings


def _request(text: str) -> AgentResolveDocumentRequest:
    return AgentResolveDocumentRequest(
        schema_version=REQUEST_SCHEMA_VERSION,
        request_id="m6-graph-test",
        document=AgentDocument(document_id=1, parse_run_id=2),
        trade_date="2026-05-24",
        chunks=[AgentDocumentChunk(chunk_index=0, text=text)],
        limits=AgentLimits(max_intents=10),
    )
