"""Request parameter types (TypedDicts) for the keyword arguments of every method."""

from __future__ import annotations

import os
from pathlib import Path
from typing import IO, Any, Dict, Iterable, List, Literal, Optional, Tuple, Union

from typing_extensions import Required, TypedDict

from ._outputs import type_of_name

__all__ = [
    "RequestOptions",
    "BillableParams",
    "FileInput",
    "ChatMessageParam",
    "ChatCompletionCreateParams",
    "EmbeddingCreateParams",
    "ImageGenerateParams",
    "ImageEditParams",
    "SpeechCreateParams",
    "TranscriptionCreateParams",
    "TaskCreateParams",
    "TaskListParams",
    "VideoCreateParams",
    "VideoListParams",
    "MessageCreateParams",
    "ResponseCreateParams",
    "FileCreateParams",
    "FileListParams",
    "FileUpdateParams",
]

FileInput = Union[bytes, "os.PathLike[str]", Tuple[str, bytes], Tuple[str, bytes, str], IO[bytes]]
"""Bytes, a path, ``(filename, bytes[, content_type])`` or an open binary file."""


class RequestOptions(TypedDict, total=False):
    """Per-call options, accepted by every method next to its parameters."""

    idempotency_key: str
    """Idempotency-Key of a POST. Generated per call when omitted and reused by every retry."""
    timeout: float
    """Seconds for one attempt."""
    max_retries: int
    extra_headers: Dict[str, str]
    extra_body: Dict[str, Any]
    """Further top-level body members, e.g. model parameters of the model ``input_schema``."""


class BillableParams(RequestOptions, total=False):
    """Members every billable call accepts besides its own parameters."""

    max_cost_estimate: str
    """Limit on the cost estimate in USD, a decimal string with at most 4 places, e.g. ``"0.5000"``. A
    request whose conservative estimate is above it raises :class:`MaxCostEstimateExceededError` before any
    work; a chat sent without ``max_tokens`` has its output limit lowered to what the amount affords. It
    checks the estimate only: the charge follows actual usage and can be above it."""


class ChatMessageParam(TypedDict, total=False):
    role: Required[Literal["system", "developer", "user", "assistant", "tool"]]
    content: Union[str, List[Dict[str, Any]], None]
    name: str
    tool_calls: List[Dict[str, Any]]
    tool_call_id: str


class ChatCompletionCreateParams(BillableParams, total=False):
    model: Required[str]
    messages: Required[Iterable[Union[ChatMessageParam, Dict[str, Any]]]]
    max_tokens: int
    max_completion_tokens: int
    temperature: float
    top_p: float
    presence_penalty: float
    frequency_penalty: float
    stop: Union[str, List[str]]
    seed: int
    tools: List[Dict[str, Any]]
    tool_choice: Union[Literal["none", "auto", "required"], Dict[str, Any]]
    parallel_tool_calls: bool
    response_format: Dict[str, Any]
    reasoning_effort: str
    user: str


class EmbeddingCreateParams(BillableParams, total=False):
    model: Required[str]
    input: Required[Union[str, List[str]]]
    encoding_format: Literal["float", "base64"]
    dimensions: int
    user: str


class ImageGenerateParams(BillableParams, total=False):
    model: Required[str]
    prompt: Required[str]
    n: int
    size: str
    response_format: Literal["url", "b64_json"]
    user: str


class ImageEditParams(BillableParams, total=False):
    model: Required[str]
    prompt: Required[str]
    image: Required[Union[str, List[str], FileInput, List[FileInput]]]
    """URL(s) (HTTPS, ``data:`` or a file URL) sent as JSON, or file(s) sent as multipart."""
    mask: Union[str, FileInput]
    n: int
    size: str
    response_format: Literal["url", "b64_json"]
    user: str


class SpeechCreateParams(BillableParams, total=False):
    model: Required[str]
    input: Required[str]
    voice: Required[str]
    response_format: Literal["mp3", "opus", "aac", "flac", "wav", "pcm"]
    speed: float
    user: str


class TranscriptionCreateParams(BillableParams, total=False):
    file: Required[FileInput]
    model: Required[str]
    language: str
    prompt: str
    response_format: Literal["json", "verbose_json", "text", "srt", "vtt"]
    temperature: float
    user: str


class TaskCreateParams(BillableParams, total=False):
    model: Required[str]
    input: Required[Dict[str, Any]]
    """Model input, validated against the model ``input_schema``."""
    webhook_url: str
    metadata: Dict[str, str]
    user: str


class TaskListParams(TypedDict, total=False):
    limit: int
    cursor: str
    status: Literal["queued", "processing", "succeeded", "failed", "canceled"]
    model: str
    created_after: int
    created_before: int


class VideoCreateParams(BillableParams, total=False):
    model: Required[str]
    prompt: str
    seconds: Union[str, int]
    size: str
    input_reference: Union[str, Dict[str, str], FileInput]
    webhook_url: str
    metadata: Dict[str, str]
    user: str


class VideoListParams(TypedDict, total=False):
    after: str
    limit: int
    order: Literal["asc", "desc"]


class MessageCreateParams(BillableParams, total=False):
    model: Required[str]
    max_tokens: Required[int]
    messages: Required[List[Dict[str, Any]]]
    system: Union[str, List[Dict[str, Any]]]
    temperature: float
    top_p: float
    top_k: int
    stop_sequences: List[str]
    tools: List[Dict[str, Any]]
    tool_choice: Dict[str, Any]
    metadata: Dict[str, Any]
    thinking: Dict[str, Any]


class ResponseCreateParams(BillableParams, total=False):
    model: Required[str]
    input: Required[Union[str, List[Dict[str, Any]]]]
    instructions: str
    max_output_tokens: int
    temperature: float
    top_p: float
    tools: List[Dict[str, Any]]
    tool_choice: Union[str, Dict[str, Any]]
    text: Dict[str, Any]
    reasoning: Dict[str, Any]
    metadata: Dict[str, str]
    user: str


class FileCreateParams(RequestOptions, total=False):
    filename: Required[str]
    content_type: Required[str]
    size: Required[int]
    sha256: str
    """Hex SHA-256 of the content; required when ``purpose`` is ``"library"``."""
    purpose: Literal["input", "library"]
    """``"library"`` keeps the file in the asset library until it is deleted; omitted, it is a
    one-off input that expires."""
    folder: str
    """Library only: folder path, segments separated by ``/``."""
    tags: List[str]
    """Library only."""


class FileListParams(TypedDict, total=False):
    cursor: str
    limit: int
    folder: str
    """Only the files in this folder (``""`` is the top level)."""
    recursive: bool
    """With ``folder``, include the folders below it."""
    type: Literal["image", "video", "audio", "3d", "document"]
    tag: str
    q: str
    """Only files whose name contains this text."""


class FileUpdateParams(RequestOptions, total=False):
    filename: str
    folder: str
    """The new folder path; ``""`` moves the file to the top level."""
    tags: List[str]
    """Replaces the tags of the file; ``[]`` clears them."""


OPTION_KEYS = frozenset(RequestOptions.__annotations__)


def split(params: Dict[str, Any]) -> Tuple[Dict[str, Any], Dict[str, Any]]:
    """(body, options) of a method's keyword arguments; ``None`` body members are dropped."""
    body = {k: v for k, v in params.items() if k not in OPTION_KEYS and v is not None}
    opts = {k: v for k, v in params.items() if k in OPTION_KEYS and v is not None}
    return body, opts


def is_file(v: Any) -> bool:
    return isinstance(v, (bytes, bytearray, os.PathLike)) or (isinstance(v, tuple) and len(v) in (2, 3)) or hasattr(v, "read")


def to_file(v: Any, default_name: str = "file") -> Tuple[str, bytes, Optional[str]]:
    """Normalises a :data:`FileInput` to ``(filename, bytes, content_type)``."""
    if isinstance(v, (bytes, bytearray)):
        return default_name, bytes(v), None
    if isinstance(v, os.PathLike):
        p = Path(v)
        return p.name, p.read_bytes(), type_of_name(p.name)
    if isinstance(v, tuple):
        name, data = v[0], v[1]
        return name, bytes(data), (v[2] if len(v) == 3 else type_of_name(name))
    if hasattr(v, "read"):
        data = v.read()
        name = os.path.basename(getattr(v, "name", "") or default_name)
        return name, data, type_of_name(name)
    raise TypeError(f"unsupported file input: {type(v).__name__}")
