import json
from http.server import BaseHTTPRequestHandler
import socket
from urllib.error import URLError

import httpx
import pytest

from app.config import AgentSettings, LLMSettings
from app.llm_client import LLMClient


class QuietHTTPHandler(BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        return


def test_llm_client_extracts_raw_intents_from_chat_completion():
    requests = []

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        payload = json.loads(request.content.decode("utf-8"))
        assert payload["model"] == "m4-test-model"
        assert payload["response_format"] == {"type": "json_object"}
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "新易盛",
                                            "direction": "LONG",
                                            "reference_price": 88.8,
                                            "reference_price_note": "explicit_price_mention",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": ["volatility"],
                                            "confidence": 0.81,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))
    intents = client.extract_raw_intents("推荐新易盛", max_intents=5)

    assert len(intents) == 1
    assert intents[0].raw_symbol == "新易盛"
    assert requests[0].headers["authorization"] == "Bearer test-key"


def test_llm_client_extracts_and_normalizes_first_document_author():
    def handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content.decode("utf-8"))
        assert "first human analyst or author" in payload["messages"][0]["content"]
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "author": "张豪杰、韩笑",
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "002353.SZ",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "price_missing_in_text",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.8,
                                        }
                                    ],
                                },
                                ensure_ascii=False,
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    extraction = client.extract_document(
        "张豪杰（分析师） 韩笑（分析师） 推荐杰瑞股份",
        max_intents=5,
    )

    assert extraction.author == "张豪杰"
    assert extraction.raw_intents[0].raw_symbol == "002353.SZ"


def test_llm_default_stdlib_transport_posts_and_retries_5xx(run_http_server):
    observed = {"attempts": 0, "authorization": "", "model": ""}

    class Handler(QuietHTTPHandler):
        def do_POST(self):
            observed["attempts"] += 1
            length = int(self.headers["Content-Length"])
            payload = json.loads(self.rfile.read(length))
            observed["authorization"] = self.headers["Authorization"]
            observed["model"] = payload["model"]
            if observed["attempts"] == 1:
                body = b"temporary upstream failure"
                self.send_response(502, "Bad Gateway")
                self.send_header("Content-Type", "text/plain")
            else:
                body = json.dumps(_chat_completion_payload("新易盛")).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    endpoint = f"http://{run_http_server(Handler)}/v1/chat/completions"
    client = LLMClient(
        _settings(endpoint=endpoint, max_retries=1),
        sleep=lambda _: None,
    )

    intents = client.extract_raw_intents("推荐新易盛", max_intents=5)

    assert intents[0].raw_symbol == "新易盛"
    assert observed == {
        "attempts": 2,
        "authorization": "Bearer test-key",
        "model": "m4-test-model",
    }


def test_llm_default_stdlib_transport_redacts_api_key_from_error(run_http_server):
    class Handler(QuietHTTPHandler):
        def do_POST(self):
            body = b"provider echoed test-key"
            self.send_response(500, "Internal Server Error")
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    endpoint = f"http://{run_http_server(Handler)}/v1/chat/completions"
    client = LLMClient(_settings(endpoint=endpoint), sleep=lambda _: None)

    with pytest.raises(RuntimeError) as exc:
        client.extract_raw_intents("推荐新易盛", max_intents=5)

    assert "test-key" not in str(exc.value)
    assert "[REDACTED]" in str(exc.value)


def test_llm_default_stdlib_transport_retries_timeout(monkeypatch):
    attempts = 0

    def timeout_urlopen(request, timeout):
        nonlocal attempts
        attempts += 1
        raise URLError(socket.timeout("test-key must stay private"))

    monkeypatch.setattr("app.http_client.open_url", timeout_urlopen)
    client = LLMClient(_settings(max_retries=1), sleep=lambda _: None)

    with pytest.raises(RuntimeError) as exc:
        client.extract_raw_intents("推荐新易盛", max_intents=5)

    assert attempts == 2
    assert "timed out" in str(exc.value)
    assert "test-key" not in str(exc.value)


def test_llm_client_retries_5xx():
    attempts = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal attempts
        attempts += 1
        if attempts == 1:
            return httpx.Response(500, text="temporary")
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "旭创",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "price_missing_in_text",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.7,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(
        _settings(max_retries=1),
        httpx.Client(transport=httpx.MockTransport(handler)),
        sleep=lambda _: None,
    )

    intents = client.extract_raw_intents("推荐旭创", max_intents=5)
    assert attempts == 2
    assert intents[0].raw_symbol == "旭创"


def test_llm_client_does_not_retry_provider_moderation_block():
    attempts = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal attempts
        attempts += 1
        return httpx.Response(
            500,
            text=(
                '{"error":{"message":"Smart moderation blocked by hashlinear_model",'
                '"code":"MODERATION_BLOCKED"}}'
            ),
        )

    client = LLMClient(
        _settings(max_retries=2),
        httpx.Client(transport=httpx.MockTransport(handler)),
    )

    with pytest.raises(RuntimeError, match="Smart moderation blocked by hashlinear_model"):
        client.extract_raw_intents("text", max_intents=5)

    assert attempts == 1


def test_llm_client_retries_invalid_model_output():
    attempts = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal attempts
        attempts += 1
        if attempts == 1:
            return httpx.Response(
                200,
                json={
                    "choices": [
                        {
                            "message": {
                                "content": '{"raw_intents":[]}\n{"extra":true}',
                            }
                        }
                    ]
                },
            )
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300502.SZ",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "price_missing_in_text",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.7,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(
        _settings(max_retries=1),
        httpx.Client(transport=httpx.MockTransport(handler)),
        sleep=lambda _: None,
    )

    intents = client.extract_raw_intents("recommend 300502.SZ", max_intents=5)

    assert attempts == 2
    assert intents[0].raw_symbol == "300502.SZ"


def test_llm_client_sends_configured_extra_headers():
    requests = []

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300502.SZ",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "price_missing_in_text",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.7,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(
        _settings(
            extra_headers={
                "X-Client-Name": "finance-sys-agent",
                "X-Request-Source": "m9-real-history",
                "Accept-Language": "zh-CN",
            }
        ),
        httpx.Client(transport=httpx.MockTransport(handler)),
    )

    intents = client.extract_raw_intents("recommend 300502.SZ", max_intents=5)

    assert intents[0].raw_symbol == "300502.SZ"
    assert requests[0].headers["x-client-name"] == "finance-sys-agent"
    assert requests[0].headers["x-request-source"] == "m9-real-history"
    assert requests[0].headers["accept-language"] == "zh-CN"
    assert requests[0].headers["authorization"] == "Bearer test-key"


def test_llm_client_extra_headers_cannot_override_auth_or_content_type():
    requests = []

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300502.SZ",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "price_missing_in_text",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.7,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(
        _settings(
            extra_headers={
                "Authorization": "Bearer wrong-key",
                "Content-Type": "text/plain",
                "X-Client-Name": "finance-sys-agent",
            }
        ),
        httpx.Client(transport=httpx.MockTransport(handler)),
    )

    client.extract_raw_intents("recommend 300502.SZ", max_intents=5)

    assert requests[0].headers["authorization"] == "Bearer test-key"
    assert requests[0].headers["content-type"] == "application/json"
    assert requests[0].headers["x-client-name"] == "finance-sys-agent"


def test_llm_client_normalizes_blank_reference_price_note():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300502.SZ",
                                            "direction": "LONG",
                                            "reference_price": 88.8,
                                            "reference_price_note": "",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.8,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    intents = client.extract_raw_intents("recommend 300502.SZ reference price 88.8", max_intents=5)

    assert intents[0].reference_price_note == "explicit_price_mention"


def test_llm_client_normalizes_unknown_reference_price_note():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300308.SZ",
                                            "direction": "LONG",
                                            "reference_price": 0,
                                            "reference_price_note": "text_specified",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.8,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    intents = client.extract_raw_intents("recommend 300308.SZ", max_intents=5)

    assert intents[0].reference_price_note == "price_missing_in_text"


def test_llm_client_normalizes_raw_symbol_with_ts_code_and_name():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "choices": [
                    {
                        "message": {
                            "content": json.dumps(
                                {
                                    "raw_intents": [
                                        {
                                            "intent_id": "intent-1",
                                            "raw_symbol": "300502.SZ 新易盛",
                                            "direction": "LONG",
                                            "reference_price": 88.8,
                                            "reference_price_note": "explicit_price_mention",
                                            "thesis": "source text supports recommendation",
                                            "evidence": [
                                                {"chunk_index": 0, "text": "source evidence"}
                                            ],
                                            "risks": [],
                                            "confidence": 0.8,
                                        }
                                    ]
                                }
                            )
                        }
                    }
                ]
            },
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    intents = client.extract_raw_intents("recommend 300502.SZ 新易盛", max_intents=5)

    assert intents[0].raw_symbol == "300502.SZ"


def test_llm_client_rejects_invalid_model_output():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={"choices": [{"message": {"content": '{"raw_intents":[{"raw_symbol":"新易盛"}]}'}}]},
        )

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    with pytest.raises(Exception):
        client.extract_raw_intents("推荐新易盛", max_intents=5)


def _settings(**overrides):
    values = {
        "enabled": True,
        "endpoint": "https://llm.test/v1/chat/completions",
        "api_key": "test-key",
        "model": "m4-test-model",
        "timeout_ms": 5000,
        "max_retries": 0,
    }
    values.update(overrides)
    return AgentSettings(config_source="test", llm=LLMSettings(**values))


def _chat_completion_payload(raw_symbol: str):
    return {
        "choices": [
            {
                "message": {
                    "content": json.dumps(
                        {
                            "raw_intents": [
                                {
                                    "intent_id": "intent-stdlib",
                                    "raw_symbol": raw_symbol,
                                    "direction": "LONG",
                                    "reference_price": 0,
                                    "reference_price_note": "price_missing_in_text",
                                    "thesis": "source text supports recommendation",
                                    "evidence": [
                                        {"chunk_index": 0, "text": "source evidence"}
                                    ],
                                    "risks": [],
                                    "confidence": 0.8,
                                }
                            ]
                        }
                    )
                }
            }
        ]
    }


def test_llm_client_normalizes_raw_symbol_with_hong_kong_code():
    def handler(request: httpx.Request) -> httpx.Response:
        intent = {
            "intent_id": "intent-1",
            "raw_symbol": "腾讯控股(00700.HK)",
            "direction": "LONG",
            "reference_price": 0,
            "reference_price_note": "price_missing_in_text",
            "thesis": "source text supports recommendation",
            "evidence": [{"chunk_index": 0, "text": "source evidence"}],
            "risks": [],
            "confidence": 0.8,
        }
        return httpx.Response(200, json={"choices": [{"message": {"content": json.dumps({"raw_intents": [intent]})}}]})

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    intents = client.extract_raw_intents("recommend 腾讯控股(00700.HK)", max_intents=5)

    assert intents[0].raw_symbol == "00700.HK"


def test_llm_client_normalizes_participation_types_and_warns_on_slips():
    requests = []

    def intent(index, **extra):
        return {
            "intent_id": f"intent-{index}",
            "raw_symbol": f"60000{index}.SH",
            "direction": "LONG",
            "reference_price": 0,
            "reference_price_note": "price_missing_in_text",
            "thesis": "source text supports recommendation",
            "evidence": [{"chunk_index": 0, "text": "source evidence"}],
            "risks": [],
            "confidence": 0.8,
            **extra,
        }

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(json.loads(request.content.decode("utf-8")))
        items = [
            intent(1, participation_type=" hold "),
            intent(2),
            intent(3, participation_type="买入"),
            intent(4, participation_type=""),
            intent(5, participation_type="REPORT"),
        ]
        return httpx.Response(200, json={"choices": [{"message": {"content": json.dumps({"raw_intents": items})}}]})

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    extraction = client.extract_document("source", max_intents=0)

    assert [item.participation_type for item in extraction.raw_intents] == ["HOLD", "", "", "", "REPORT"]
    assert extraction.warnings == [
        "participation_type missing on 2 of 5 raw intents; recorded as unlabelled",
        "raw_intents[2] participation_type '买入' is not one of BUY, HOLD, RECOMMEND, WATCH, REPORT; recorded as unlabelled",
    ]
    shape = requests[0]["messages"][1]["content"]
    assert '"participation_type":"BUY|HOLD|RECOMMEND|WATCH|REPORT"' in shape


def test_llm_client_labelled_extraction_has_no_warnings():
    def handler(request: httpx.Request) -> httpx.Response:
        payload = _chat_completion_payload("新易盛")
        content = json.loads(payload["choices"][0]["message"]["content"])
        content["raw_intents"][0]["participation_type"] = "WATCH"
        payload["choices"][0]["message"]["content"] = json.dumps(content)
        return httpx.Response(200, json=payload)

    client = LLMClient(_settings(), httpx.Client(transport=httpx.MockTransport(handler)))

    extraction = client.extract_document("source", max_intents=0)

    assert extraction.raw_intents[0].participation_type == "WATCH"
    assert extraction.warnings == []
