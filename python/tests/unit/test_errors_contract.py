"""Error mapping (the API's error table) and model coverage of the OpenAPI schemas."""

from __future__ import annotations

import dataclasses
import json
import typing
from typing import Any, Dict

import pytest

import vber
from vber import _types as _t
from conftest import SPEC, fixture, respond

CASES = [
    ("error_401", vber.AuthenticationError, 401, "authentication_error", "invalid_api_key"),
    ("error_404_model", vber.NotFoundError, 404, "not_found_error", "model_not_found"),
    ("error_404_task", vber.NotFoundError, 404, "not_found_error", "resource_not_found"),
    ("error_400", vber.BadRequestError, 400, "invalid_request_error", "invalid_parameter"),
    ("error_402_max_cost", vber.MaxCostExceededError, 402, "billing_error", "max_cost_exceeded"),
    ("error_429", vber.RateLimitError, 429, "rate_limit_error", "concurrency_limit_exceeded"),
    ("error_429_queue_full", vber.QueueFullError, 429, "rate_limit_error", "queue_full"),
    ("error_409_not_cancellable", vber.TaskNotCancellableError, 409, "conflict_error", "task_not_cancellable"),
    ("error_503", vber.ServiceUnavailableError, 503, "api_error", "service_unavailable"),
    ("error_messages_404", vber.NotFoundError, 404, "not_found_error", "model_not_found"),
]


@pytest.mark.parametrize("name,cls,status,type_,code", CASES)
def test_recorded_errors(make_client, name: str, cls: type, status: int, type_: str, code: str) -> None:
    fx = fixture(name)
    c, _ = make_client(lambda r, i: respond(fx))
    with pytest.raises(cls) as ei:
        c.account.retrieve()
    e = ei.value
    assert isinstance(e, vber.APIError) and isinstance(e, vber.VberError)
    assert (e.status, e.type, e.code) == (status, type_, code)
    assert e.request_id == fx["response"]["headers"]["X-Request-Id"]


SPECIAL = {
    "idempotency_key_reused": vber.IdempotencyKeyReusedError,
    "max_cost_exceeded": vber.MaxCostExceededError,
    "content_rejected": vber.ContentRejectedError,
    "input_unprocessable": vber.InputUnprocessableError,
    "task_not_cancellable": vber.TaskNotCancellableError,
    "queue_full": vber.QueueFullError,
}
BY_STATUS = {
    400: vber.BadRequestError,
    401: vber.AuthenticationError,
    402: vber.BillingError,
    403: vber.PermissionDeniedError,
    404: vber.NotFoundError,
    409: vber.ConflictError,
    422: vber.UnprocessableEntityError,
    429: vber.RateLimitError,
    500: vber.InternalServerError,
    502: vber.GenerationFailedError,
    503: vber.ServiceUnavailableError,
    504: vber.GatewayTimeoutError,
}


def test_every_catalogue_code_maps_to_its_class() -> None:
    spec = json.loads(SPEC.read_text())
    n = 0
    for row in spec["x-error-catalog"]:
        for code in row["codes"]:
            body = {"error": {"type": row["type"], "code": code, "message": "m", "request_id": "req_x"}}
            for e in (vber.make_api_error(row["status"], body), vber.make_api_error(None, body)):
                assert isinstance(e, BY_STATUS[row["status"]]), code
                if code in SPECIAL:
                    assert isinstance(e, SPECIAL[code]), code
            n += 1
    assert n == 29


def test_unknown_code_falls_back() -> None:
    assert isinstance(vber.make_api_error(402, {"error": {"code": "new", "message": "x"}}), vber.BillingError)
    e = vber.make_api_error(418, "teapot")
    assert type(e) is vber.APIError and str(e) == "418: teapot"


# Model class -> OpenAPI schema. Message, Response and StreamEvent deliberately keep their long
# tails as raw dicts (attribute access still works), so they are not listed here.
MODELS: Dict[str, Any] = {
    "Quote": vber.Quote,
    "TaskError": vber.TaskError,
    "Task": vber.Task,
    "TaskList": vber.TaskList,
    "ChatCompletion": vber.ChatCompletion,
    "ChatUsage": vber.ChatUsage,
    "ChatCompletionChunk": vber.ChatCompletionChunk,
    "ChatToolCall": vber.ChatToolCall,
    "EmbeddingsResponse": vber.EmbeddingsResponse,
    "ImagesResponse": vber.ImagesResponse,
    "TranscriptionResponse": vber.TranscriptionResponse,
    "PriceItem": vber.PriceItem,
    "ModelPricing": vber.ModelPricing,
    "Model": vber.Model,
    "ModelDetail": vber.ModelDetail,
    "ModelExample": vber.ModelExample,
    "ModelList": vber.ModelList,
    "Account": vber.Account,
    "ConcurrencyCategoryPool": vber.ConcurrencyCategoryPool,
    "ConcurrencyModelPool": vber.ConcurrencyModelPool,
    "ConcurrencyNextTier": vber.NextTier,
    "File": vber.FileObject,
    "Video": vber.Video,
    "VideoList": vber.VideoList,
    "VideoDeleted": vber.VideoDeleted,
    "TaskEvent": vber.TaskEvent,
    "BalanceLowEvent": vber.BalanceLowEvent,
    "WebhookTestEvent": vber.WebhookTestEvent,
    "MessageUsage": vber.MessageUsage,
}


@pytest.mark.parametrize("schema,cls", sorted(MODELS.items()))
def test_model_covers_schema(schema: str, cls: Any) -> None:
    spec = json.loads(SPEC.read_text())["schemas"][schema]
    fields = {f.name for f in dataclasses.fields(cls)}
    missing = set(spec.get("properties", {})) - fields
    assert not missing, f"{cls.__name__} lacks {sorted(missing)} of {schema}"
    required = set(spec.get("required", []))
    optional_in_model = {f.name for f in dataclasses.fields(cls) if f.default is not dataclasses.MISSING or f.default_factory is not dataclasses.MISSING}
    assert not (required & optional_in_model) or schema == "ModelDetail", f"{schema}: required fields with defaults {sorted(required & optional_in_model)}"


# Request schema -> the params type of the SDK method that sends it. Every schema of the contract
# that takes `max_cost` must be listed, so a new billable operation fails here until it carries it.
BILLABLE_PARAMS: Dict[str, Any] = {
    "ChatCompletionRequest": _t.ChatCompletionCreateParams,
    "EmbeddingsRequest": _t.EmbeddingCreateParams,
    "ImageGenerationRequest": _t.ImageGenerateParams,
    "ImageEditRequest": _t.ImageEditParams,
    "ImageEditMultipartRequest": _t.ImageEditParams,
    "SpeechRequest": _t.SpeechCreateParams,
    "TranscriptionRequest": _t.TranscriptionCreateParams,
    "TaskCreateRequest": _t.TaskCreateParams,
    "MessageCreateRequest": _t.MessageCreateParams,
    "ResponseCreateRequest": _t.ResponseCreateParams,
    "VideoCreateRequest": _t.VideoCreateParams,
    "VideoCreateMultipartRequest": _t.VideoCreateParams,
    # POST /v1/videos/generations is an alias of POST /v1/tasks; the SDK sends tasks.create.
    "VideoGenerationRequest": _t.TaskCreateParams,
}


def test_every_billable_request_takes_max_cost() -> None:
    schemas = json.loads(SPEC.read_text())["schemas"]
    billable = {name for name, s in schemas.items() if "max_cost" in s.get("properties", {}) and name.endswith("Request")}
    assert billable == set(BILLABLE_PARAMS), f"map these request schemas to their params: {sorted(billable ^ set(BILLABLE_PARAMS))}"
    for name, params in BILLABLE_PARAMS.items():
        assert typing.get_type_hints(params).get("max_cost") is str, f"{params.__name__} lacks max_cost ({name})"


def test_queue_full_details_are_always_a_dict() -> None:
    fx = fixture("error_429_queue_full")["response"]["body"]
    e = vber.make_api_error(429, fx)
    assert isinstance(e, vber.QueueFullError) and isinstance(e.details, dict) and "queued" in e.details
    bare = vber.make_api_error(429, {"error": {"type": "rate_limit_error", "code": "queue_full", "message": "m"}})
    assert isinstance(bare, vber.QueueFullError) and bare.details == {}
    assert vber.make_api_error(429, {"error": {"code": "rate_limit_exceeded", "message": "m"}}).details is None
