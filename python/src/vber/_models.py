"""Typed response models of the vber.ai API (api/openapi.yaml), as dataclasses.

Every model keeps the raw JSON it was decoded from: fields the SDK does not know yet (a newer API)
stay reachable as attributes (``obj.some_new_field``) and through ``obj.to_dict()``. Transport facts
(request id, ``X-Cost``, rate-limit headers) are on ``obj.meta``.
"""

from __future__ import annotations

import dataclasses
import sys
import types
import typing
from dataclasses import dataclass
from typing import Any, ClassVar, Dict, List, Literal, Optional, Type, TypeVar, Union

from ._outputs import OutputFile, output_files

__all__ = [
    "BaseModel",
    "ResponseMeta",
    "RateLimit",
    "ConcurrencySlots",
    "Quote",
    "TaskError",
    "Task",
    "TaskList",
    "ChatToolCallFunction",
    "ChatToolCall",
    "ChatCompletionMessage",
    "ChatCompletionChoice",
    "PromptTokensDetails",
    "CompletionTokensDetails",
    "ChatUsage",
    "ChatCompletion",
    "ChoiceDeltaToolCallFunction",
    "ChoiceDeltaToolCall",
    "ChoiceDelta",
    "ChatCompletionChunkChoice",
    "ChatCompletionChunk",
    "Embedding",
    "EmbeddingsUsage",
    "EmbeddingsResponse",
    "ImageData",
    "ImagesResponse",
    "TranscriptionSegment",
    "TranscriptionResponse",
    "PriceItem",
    "PriceReference",
    "ModelPricing",
    "Model",
    "ModelExample",
    "ModelDetail",
    "ModelList",
    "NextTier",
    "ConcurrencyCategoryPool",
    "ConcurrencyModelPool",
    "Concurrency",
    "AccountLimits",
    "AccountKey",
    "Account",
    "FileUpload",
    "FileMedia",
    "FileObject",
    "FileList",
    "FileDeleted",
    "FileUsageFolder",
    "FileUsage",
    "Video",
    "VideoList",
    "VideoDeleted",
    "MessageUsage",
    "Message",
    "ResponseUsage",
    "Response",
    "StreamEvent",
    "TaskEvent",
    "BalanceLowData",
    "BalanceLowEvent",
    "WebhookTestData",
    "WebhookTestEvent",
    "WebhookEvent",
]

Money = str
"""A USD amount as a decimal string with exactly 4 places (``"0.2351"``). Never a float."""

TaskStatus = Literal["queued", "processing", "succeeded", "failed", "canceled"]


@dataclass(frozen=True)
class RateLimit:
    limit: int
    remaining: int
    reset: int


@dataclass(frozen=True)
class ConcurrencySlots:
    """``X-Concurrency-*`` of a synchronous generation response: ``limit`` of the concurrency pool
    the request counted in, and ``remaining``, how many more requests you can start now (the pool's
    free slots once it was admitted, or fewer when the API key's own concurrency limit leaves
    fewer)."""

    limit: int
    remaining: int


@dataclass(frozen=True)
class ResponseMeta:
    """Transport facts of a response, read from the platform headers."""

    status: int
    request_id: Optional[str]
    """``X-Request-Id``: quote it in support requests."""
    cost: Optional[Money]
    """``X-Cost``: the final charge of a billable call, when sent."""
    rate_limit: Optional[RateLimit]
    idempotency_key: Optional[str]
    """The ``Idempotency-Key`` the SDK sent (POST only)."""
    headers: Dict[str, str]
    concurrency: Optional[ConcurrencySlots] = None
    """The concurrency pool of a synchronous generation response; ``None`` when the pool is
    unlimited or the call is not one."""


_HINTS: Dict[type, Dict[str, Any]] = {}


def _hints(cls: type) -> Dict[str, Any]:
    h = _HINTS.get(cls)
    if h is None:
        h = typing.get_type_hints(cls, globalns=vars(sys.modules[cls.__module__]))
        _HINTS[cls] = h
    return h


def _convert(tp: Any, value: Any) -> Any:
    if value is None:
        return None
    origin = typing.get_origin(tp)
    if origin is Union or (sys.version_info >= (3, 10) and origin is types.UnionType):
        for arg in typing.get_args(tp):
            if arg is type(None):
                continue
            if isinstance(arg, type) and issubclass(arg, BaseModel):
                if isinstance(value, dict):
                    return arg.from_dict(value)
                continue
            return _convert(arg, value)
        return value
    if origin in (list, List) and isinstance(value, list):
        (inner,) = typing.get_args(tp) or (Any,)
        return [_convert(inner, v) for v in value]
    if origin in (dict, Dict) and isinstance(value, dict):
        args = typing.get_args(tp)
        inner = args[1] if len(args) == 2 else Any
        return {k: _convert(inner, v) for k, v in value.items()}
    if isinstance(tp, type) and issubclass(tp, BaseModel) and isinstance(value, dict):
        return tp.from_dict(value)
    return value


_M = TypeVar("_M", bound="BaseModel")


@dataclass
class BaseModel:
    """Base of every response model."""

    _aliases: ClassVar[Dict[str, str]] = {}

    @classmethod
    def from_dict(cls: Type[_M], data: Dict[str, Any]) -> _M:
        hints = _hints(cls)
        kwargs: Dict[str, Any] = {}
        for f in dataclasses.fields(cls):
            key = cls._aliases.get(f.name, f.name)
            kwargs[f.name] = _convert(hints.get(f.name, Any), data.get(key))
        obj = cls(**kwargs)
        object.__setattr__(obj, "_raw", data)
        return obj

    def to_dict(self) -> Dict[str, Any]:
        """The JSON object exactly as the API returned it."""
        raw = self.__dict__.get("_raw")
        if raw is not None:
            return dict(raw)
        return dataclasses.asdict(self)

    @property
    def meta(self) -> Optional[ResponseMeta]:
        """Request id, ``X-Cost`` and rate-limit facts of the response this object came from."""
        return self.__dict__.get("_meta")

    def __getattr__(self, name: str) -> Any:
        if name.startswith("__") or name in ("_raw", "_meta"):
            raise AttributeError(name)
        raw = self.__dict__.get("_raw") or {}
        if name in raw:
            return raw[name]
        raise AttributeError(f"{type(self).__name__} has no field {name!r}")


def _model(cls: Any) -> Any:
    return dataclass(eq=True, repr=True)(cls)


# ---- common -------------------------------------------------------------------------------------


@_model
class Quote(BaseModel):
    """Returned by every ``quote()`` (``dry_run``). Nothing runs and nothing is charged.

    ``cost_estimate`` is a conservative estimate sized from the request, not a cap: the final charge
    follows the actual usage (``charge_basis == "actual_usage"``), is usually lower, and can be higher
    when the model used more than estimated, whether or not the call sets ``max_cost_estimate``: that limit
    checks the estimate only.
    """

    object: str
    cost_estimate: Money
    currency: str
    charge_basis: Literal["actual_usage"]
    max_cost_estimate: Optional[Money]


@_model
class TaskError(BaseModel):
    type: str
    code: str
    message: str
    param: Optional[str] = None


@_model
class Task(BaseModel):
    """A unified asynchronous task. ``cost`` is set once the task is terminal; ``cost_estimate``,
    the conservative estimate it was quoted (not a cap), stays beside it so the two can be compared,
    and ``max_cost_estimate`` is the limit on the estimate it was created under (``None`` when none was
    set): ``cost`` follows the actual usage and can be above it. While
    ``queued`` (waiting for a free concurrency slot), ``queue_position`` is its place in its pool's
    queue (1 = next to start); ``None`` in every other status."""

    id: str
    object: str
    model: str
    status: TaskStatus
    queue_position: Optional[int]
    progress: int
    output: Optional[Dict[str, Any]]
    output_expired: bool
    """``True`` once the result files are gone (retention ended at ``expires_at``, or they were
    deleted): ``output`` then carries no URLs."""
    error: Optional[TaskError]
    cost: Optional[Money]
    cost_estimate: Optional[Money]
    max_cost_estimate: Optional[Money]
    currency: str
    usage: Optional[Dict[str, Any]]
    created_at: int
    queued_at: Optional[int]
    """When it began waiting in the queue; ``None`` when it started as soon as it was created."""
    started_at: Optional[int]
    """When it left the queue and started; ``None`` while queued and if it never started."""
    completed_at: Optional[int]
    expires_at: int
    metadata: Optional[Dict[str, str]]

    @property
    def is_terminal(self) -> bool:
        return self.status in ("succeeded", "failed", "canceled")

    @property
    def is_cancellable(self) -> bool:
        """Only a ``queued`` task (it has not started) can be canceled. The status can change between
        a read and a cancel, so the cancel's answer is the authority."""
        return self.status == "queued"

    def output_files(self) -> List[OutputFile]:
        """Every result file in ``output``, each once, with what it is (``type``, ``role``, ``format``)
        and the ``filename`` to save it under: the main artefact first."""
        return output_files(self.output)

    def output_urls(self) -> List[str]:
        """The URL of every file of ``output_files()``, in the same order."""
        return [f.url for f in self.output_files()]


@_model
class TaskList(BaseModel):
    object: str
    data: List[Task]
    next_cursor: Optional[str]


# ---- chat ---------------------------------------------------------------------------------------


@_model
class ChatToolCallFunction(BaseModel):
    name: str
    arguments: str


@_model
class ChatToolCall(BaseModel):
    id: str
    type: str
    function: ChatToolCallFunction


@_model
class ChatCompletionMessage(BaseModel):
    role: str
    content: Optional[str]
    reasoning_content: Optional[str] = None
    refusal: Optional[str] = None
    tool_calls: Optional[List[ChatToolCall]] = None


@_model
class ChatCompletionChoice(BaseModel):
    index: int
    message: ChatCompletionMessage
    finish_reason: Optional[str]


@_model
class PromptTokensDetails(BaseModel):
    cached_tokens: Optional[int] = None
    cache_write_tokens: Optional[int] = None
    audio_tokens: Optional[int] = None
    cached_audio_tokens: Optional[int] = None


@_model
class CompletionTokensDetails(BaseModel):
    reasoning_tokens: Optional[int] = None
    audio_tokens: Optional[int] = None


@_model
class ChatUsage(BaseModel):
    prompt_tokens: int
    completion_tokens: int
    total_tokens: int
    cost: Money
    currency: str
    prompt_tokens_details: Optional[PromptTokensDetails] = None
    completion_tokens_details: Optional[CompletionTokensDetails] = None


@_model
class ChatCompletion(BaseModel):
    id: str
    object: str
    created: int
    model: str
    choices: List[ChatCompletionChoice]
    usage: ChatUsage
    system_fingerprint: Optional[str] = None


@_model
class ChoiceDeltaToolCallFunction(BaseModel):
    name: Optional[str] = None
    arguments: Optional[str] = None


@_model
class ChoiceDeltaToolCall(BaseModel):
    index: int
    id: Optional[str] = None
    type: Optional[str] = None
    function: Optional[ChoiceDeltaToolCallFunction] = None


@_model
class ChoiceDelta(BaseModel):
    role: Optional[str] = None
    content: Optional[str] = None
    reasoning_content: Optional[str] = None
    refusal: Optional[str] = None
    tool_calls: Optional[List[ChoiceDeltaToolCall]] = None


@_model
class ChatCompletionChunkChoice(BaseModel):
    index: int
    delta: ChoiceDelta
    finish_reason: Optional[str]


@_model
class ChatCompletionChunk(BaseModel):
    id: str
    object: str
    created: int
    model: str
    choices: List[ChatCompletionChunkChoice]
    usage: Optional[ChatUsage] = None


# ---- embeddings, images, audio ------------------------------------------------------------------


@_model
class Embedding(BaseModel):
    object: str
    index: int
    embedding: Union[List[float], str]


@_model
class EmbeddingsUsage(BaseModel):
    prompt_tokens: int
    total_tokens: int
    cost: Money
    currency: str


@_model
class EmbeddingsResponse(BaseModel):
    object: str
    data: List[Embedding]
    model: str
    usage: EmbeddingsUsage


@_model
class ImageData(BaseModel):
    url: Optional[str] = None
    b64_json: Optional[str] = None
    revised_prompt: Optional[str] = None
    #: What the image is when a request returns more than its result (``base`` and ``layer``
    #: for an image split into layers); ``None`` for the result itself.
    role: Optional[str] = None
    #: Place in the stack, ``0`` at the bottom.
    index: Optional[int] = None
    name: Optional[str] = None
    description: Optional[str] = None
    #: Where the image sits on the base image, in pixels: ``[left, top, right, bottom]``.
    box: Optional[List[int]] = None
    width: Optional[int] = None
    height: Optional[int] = None


@_model
class ImagesResponse(BaseModel):
    created: int
    data: List[ImageData]
    cost: Money
    currency: str
    usage: Optional[Dict[str, Any]] = None


@_model
class TranscriptionSegment(BaseModel):
    id: int
    start: float
    end: float
    text: str


@_model
class TranscriptionResponse(BaseModel):
    text: str
    cost: Money
    currency: str
    usage: Optional[Dict[str, Any]]
    language: Optional[str] = None
    duration: Optional[float] = None
    segments: Optional[List[TranscriptionSegment]] = None


# ---- models -------------------------------------------------------------------------------------


@_model
class PriceReference(BaseModel):
    """A price restated per one unit of another meter, for display only (approximate)."""

    meter: str
    price: str


@_model
class PriceItem(BaseModel):
    meter: str
    per: int
    price: str
    """Exact decimal string with 4 to 9 places."""
    conditions: Optional[Dict[str, Any]] = None
    label: Optional[str] = None
    reference: Optional[PriceReference] = None
    """The same price in a unit people know, for display only (a token-billed video model: the
    price of one second). The charge is always the ``meter`` quantity × ``price``."""
    increment: Optional[str] = None
    """The started unit the line is charged in: the quantity is rounded up to a multiple of it before
    ``price`` applies (``"1"``: every started second). ``None``: the exact quantity."""
    included: Optional[int] = None
    """How many units of the line every request gets without charge (``1``: the first input image is
    free). ``None``: every unit is charged."""


@_model
class ModelPricing(BaseModel):
    currency: str
    type: Literal["rates", "quote"]
    starting_price: Optional[PriceItem]
    items: List[PriceItem]
    min_charge: Optional[Money] = None


@_model
class Model(BaseModel):
    id: str
    object: str
    display_name: str
    modality: str
    task_types: List[str]
    mode: Literal["sync", "async"]
    endpoint: str
    status: str
    tags: List[str]
    description: str
    pricing: ModelPricing
    created_at: int
    vendor: Optional[str] = None
    retires_at: Optional[int] = None
    """Unix time (seconds) a ``deprecated`` model stops working: from then on it leaves the list and
    calls to it fail with ``model_retired`` (for 90 days, then ``model_not_found``). ``None`` when
    no end time is set."""
    replacement: Optional[str] = None
    """ID of the model to move to; ``None`` when none is named."""


@_model
class ModelExample(BaseModel):
    title: str
    input: Dict[str, Any]
    output_preview: Optional[Dict[str, Any]] = None


@_model
class ModelDetail(Model):
    chat_inputs: Optional[List[str]] = None
    """Kinds of file a chat model reads in its messages beside text: ``image``, ``audio``, ``video``,
    ``document``. ``None``: text only, or not a chat model."""
    input_schema: Dict[str, Any] = dataclasses.field(default_factory=dict)
    output_schema: Dict[str, Any] = dataclasses.field(default_factory=dict)
    examples: List[ModelExample] = dataclasses.field(default_factory=list)


@_model
class ModelList(BaseModel):
    object: str
    data: List[Model]


# ---- account ------------------------------------------------------------------------------------


@_model
class NextTier(BaseModel):
    min_spend: Money
    concurrency: int
    remaining: Money


@_model
class ConcurrencyCategoryPool(BaseModel):
    """The pool shared by a category's models that have no pool of their own. ``limit`` ``None``
    means unlimited, ``0`` that the pool's models are not available."""

    category: str
    limit: Optional[int]
    in_use: int
    queued: int
    next_tier: Optional[NextTier]
    downgrade_to: Optional[int]


@_model
class ConcurrencyModelPool(BaseModel):
    """A model with a concurrency pool of its own; its requests do not count in the category's."""

    model: str
    category: str
    limit: Optional[int]
    in_use: int
    queued: int
    next_tier: Optional[NextTier]
    downgrade_to: Optional[int]


@_model
class Concurrency(BaseModel):
    """Concurrency limits by pool. A request to a model counts in the model's own pool when it is
    listed in ``models``, otherwise in its category's pool."""

    spend_28d: Money
    window_days: int
    downgrade_at: Optional[int]
    categories: List[ConcurrencyCategoryPool]
    models: List[ConcurrencyModelPool]


@_model
class AccountLimits(BaseModel):
    monthly_spend_limit: Optional[Money]
    month_spend: Money


@_model
class AccountKey(BaseModel):
    id: str
    name: str
    kind: str
    scopes: List[str]
    daily_limit: Optional[Money]
    monthly_limit: Optional[Money]
    day_spend: Money
    month_spend: Money
    concurrency_limit: Optional[int]


@_model
class Account(BaseModel):
    object: str
    id: str
    status: Literal["active", "restricted", "suspended"]
    balance: Money
    available: Money
    currency: str
    concurrency: Concurrency
    limits: AccountLimits
    key: AccountKey


# ---- files --------------------------------------------------------------------------------------


@_model
class FileUpload(BaseModel):
    url: str
    method: str
    headers: Dict[str, str]
    expires_at: int


@_model
class FileMedia(BaseModel):
    """What was measured from the content once the file was ``ready``; members that do not apply
    to the media type are ``None``."""

    width: Optional[int] = None
    height: Optional[int] = None
    duration_seconds: Optional[float] = None
    fps: Optional[float] = None


@_model
class FileObject(BaseModel):
    id: str
    object: str
    filename: str
    content_type: str
    size: int
    status: Literal["pending", "ready", "rejected"]
    url: Optional[str]
    """Reference URL accepted by any URL input parameter (the file ``id`` on its own is accepted the
    same way); ``None`` until ``ready``."""
    created_at: int
    expires_at: Optional[int]
    """When the file is deleted; ``None`` for a library file, which is kept until it is deleted."""
    upload: Optional[FileUpload] = None
    """Only on ``files.create``, and not there when the library already holds the same content."""
    purpose: Optional[Literal["input", "library"]] = None
    folder: Optional[str] = None
    """Library files only: the folder path; ``""`` is the top level."""
    tags: Optional[List[str]] = None
    sha256: Optional[str] = None
    media: Optional[FileMedia] = None


@_model
class FileList(BaseModel):
    object: str
    data: List[FileObject]
    next_cursor: Optional[str]


@_model
class FileDeleted(BaseModel):
    id: str
    object: str
    deleted: bool


@_model
class FileUsageFolder(BaseModel):
    path: str
    """Folder path; ``""`` is the top level."""
    files: int
    bytes: int


@_model
class FileUsage(BaseModel):
    object: str
    bytes_used: int
    bytes_limit: int
    files: int
    enabled: bool
    """Whether the account has opened its asset library. Files can be added only to an open library."""
    enabled_at: Optional[int]
    """Time the library was opened (Unix seconds); ``None`` while it is not open."""
    min_paid: Money
    """Total the account must have paid before it can open its library; ``"0.0000"`` = no condition."""
    paid: Money
    """What the account has paid so far."""
    eligible: bool
    """Whether ``paid`` has reached ``min_paid``; an open library takes no new files while it has not."""
    folders: List[FileUsageFolder]


# ---- videos (OpenAI Videos-compatible) ----------------------------------------------------------


@_model
class Video(BaseModel):
    id: str
    object: str
    model: str
    status: Literal["queued", "in_progress", "completed", "failed"]
    progress: int
    created_at: int
    completed_at: Optional[int]
    expires_at: int
    prompt: Optional[str]
    seconds: Optional[str]
    size: Optional[str]
    error: Optional[TaskError]
    cost: Optional[Money]
    cost_estimate: Optional[Money]
    currency: str


@_model
class VideoList(BaseModel):
    object: str
    data: List[Video]
    first_id: Optional[str]
    last_id: Optional[str]
    has_more: bool


@_model
class VideoDeleted(BaseModel):
    id: str
    object: str
    deleted: bool


# ---- compatibility surfaces: Anthropic Messages, OpenAI Responses -------------------------------


@_model
class MessageUsage(BaseModel):
    input_tokens: int
    output_tokens: int
    cost: Optional[Money] = None
    currency: Optional[str] = None
    cache_creation_input_tokens: Optional[int] = None
    cache_read_input_tokens: Optional[int] = None


@_model
class Message(BaseModel):
    """An Anthropic Messages-compatible response. ``content`` blocks are plain dicts."""

    id: str
    type: str
    role: str
    model: str
    content: List[Dict[str, Any]]
    stop_reason: Optional[str]
    stop_sequence: Optional[str]
    usage: MessageUsage

    @property
    def text(self) -> str:
        return "".join(b.get("text", "") for b in self.content if b.get("type") == "text")


@_model
class ResponseUsage(BaseModel):
    input_tokens: int
    output_tokens: int
    total_tokens: int
    cost: Optional[Money] = None
    currency: Optional[str] = None
    input_tokens_details: Optional[Dict[str, Any]] = None
    output_tokens_details: Optional[Dict[str, Any]] = None


@_model
class Response(BaseModel):
    """An OpenAI Responses-compatible response. ``output`` items are plain dicts."""

    id: str
    object: str
    created_at: int
    status: str
    model: str
    output: List[Dict[str, Any]]
    usage: Optional[ResponseUsage] = None
    error: Optional[Dict[str, Any]] = None
    incomplete_details: Optional[Dict[str, Any]] = None

    @property
    def output_text(self) -> str:
        parts: List[str] = []
        for item in self.output:
            if item.get("type") == "message":
                parts.extend(c.get("text", "") for c in item.get("content", []) if c.get("type") == "output_text")
        return "".join(parts)


@_model
class StreamEvent(BaseModel):
    """One event of a Messages or Responses stream; read fields by attribute (``ev.delta``)."""

    type: str


# ---- webhook events -----------------------------------------------------------------------------


@_model
class TaskEvent(BaseModel):
    id: str
    object: str
    type: Literal["task.succeeded", "task.failed", "task.canceled"]
    created_at: int
    data: Task


@_model
class BalanceLowData(BaseModel):
    available: Money
    balance: Money
    threshold: Money
    currency: str


@_model
class BalanceLowEvent(BaseModel):
    id: str
    object: str
    type: Literal["balance.low"]
    created_at: int
    data: BalanceLowData


@_model
class WebhookTestData(BaseModel):
    message: str


@_model
class WebhookTestEvent(BaseModel):
    id: str
    object: str
    type: Literal["webhook.test"]
    created_at: int
    data: WebhookTestData


WebhookEvent = Union[TaskEvent, BalanceLowEvent, WebhookTestEvent]
