"""Typed errors. API errors follow the platform error table (``type`` / ``code``), by code first."""

from __future__ import annotations

import email.utils
import re
import time
from typing import TYPE_CHECKING, Any, Dict, List, Mapping, Optional, Tuple, Type

if TYPE_CHECKING:
    from ._models import Task
    from ._outputs import OutputFile, SavedFile

__all__ = [
    "VberError",
    "APIError",
    "BadRequestError",
    "AuthenticationError",
    "BillingError",
    "PermissionDeniedError",
    "NotFoundError",
    "ModelRetiredError",
    "ConflictError",
    "TaskNotCancellableError",
    "UnprocessableEntityError",
    "IdempotencyKeyReusedError",
    "MaxCostEstimateExceededError",
    "ContentRejectedError",
    "InputUnprocessableError",
    "RateLimitError",
    "QueueFullError",
    "ServerError",
    "InternalServerError",
    "GenerationFailedError",
    "ServiceUnavailableError",
    "GatewayTimeoutError",
    "APIConnectionError",
    "APITimeoutError",
    "WaitTimeoutError",
    "TaskFailedError",
    "DownloadError",
    "FileRejectedError",
    "WebhookVerificationError",
    "make_api_error",
    "parse_retry_after",
]


class VberError(Exception):
    """Base class of every error raised by this SDK."""

    task_id: Optional[str] = None
    """The task ``tasks.run()`` / ``tasks.wait()`` was waiting for, on every error they raise once its
    ID is known (also in ``str(e)``). The task may still be running: retrieve it or wait for it again
    instead of creating a new one."""

    idempotency_key: Optional[str] = None
    """The Idempotency-Key the failed request was sent under, on every error of a POST (also in
    ``str(e)`` when its result is not known: no answer, one that cannot be read, or still running).
    Repeat the same call with this ``idempotency_key`` and nothing runs or is charged twice."""

    _unreadable = False

    def _outcome_unknown(self) -> bool:
        return self._unreadable

    def __str__(self) -> str:
        text = super().__str__()
        if self.idempotency_key and self._outcome_unknown() and self.idempotency_key not in text:
            text = f"{text} (Idempotency-Key {self.idempotency_key})"
        return f"{text} (task {self.task_id})" if self.task_id and self.task_id not in text else text


class APIError(VberError):
    """An error answered by the API."""

    def __init__(
        self,
        message: str,
        *,
        status: Optional[int] = None,
        type: Optional[str] = None,
        code: Optional[str] = None,
        param: Optional[str] = None,
        request_id: Optional[str] = None,
        retry_after: Optional[float] = None,
        details: Optional[Dict[str, Any]] = None,
        headers: Optional[Mapping[str, str]] = None,
        body: Any = None,
    ) -> None:
        where = " ".join(str(v) for v in (status, code) if v is not None)
        super().__init__(f"{where}: {message}" if where else message)
        self.message = message
        self.status = status
        """HTTP status; ``None`` for an error event inside a stream."""
        self.type = type
        self.code = code
        self.param = param
        self.request_id = request_id
        self.retry_after = retry_after
        """Seconds from ``Retry-After`` (429, 503)."""
        self.details = details
        """``concurrency_limit_exceeded`` / ``queue_full``: the refusing pool (``category``, ``model``,
        ``limit``, ``in_use``, plus ``queued`` and ``queue_limit``), or only ``limit`` and ``in_use``
        when the API key's own concurrency limit refused; ``spend_limit_exceeded``: ``scope``,
        ``spend_limit``, ``remaining``, ``resets_at``; ``model_retired``: ``retired_at``,
        ``replacement``."""
        self.headers = dict(headers) if headers is not None else {}
        self.body = body

    def _outcome_unknown(self) -> bool:
        return self._unreadable or self.code == "request_in_progress"


def unreadable(message: str, key: Optional[str], **facts: Any) -> APIError:
    """The error of a successful answer that cannot be read, or that ended early: the request ran."""
    err = APIError(message, **facts)
    err.idempotency_key = key
    err._unreadable = True
    return err


class BadRequestError(APIError):
    """400 ``invalid_request_error``."""


class AuthenticationError(APIError):
    """401 ``authentication_error``: the key is invalid or revoked."""


class BillingError(APIError):
    """402 ``billing_error``: insufficient balance, spend limit reached, estimate above max_cost_estimate, account restricted."""


class MaxCostEstimateExceededError(BillingError):
    """402 ``max_cost_estimate_exceeded``: the request's conservative estimate is above its ``max_cost_estimate``.

    Nothing ran and nothing was charged; raise ``max_cost_estimate`` or make the request smaller.
    """


class PermissionDeniedError(APIError):
    """403 ``permission_error``: account suspended, IP not allowed, key scope insufficient."""


class NotFoundError(APIError):
    """404 ``not_found_error``: unknown model or resource."""


class ModelRetiredError(NotFoundError):
    """404 ``model_retired``: the model was on sale under this ID and was retired within the last
    90 days (after that the ID answers ``model_not_found``). Nothing ran and nothing was charged.
    Never retried."""

    @property
    def retired_at(self) -> Optional[int]:
        """When the model was retired (Unix seconds)."""
        value = (self.details or {}).get("retired_at")
        return value if isinstance(value, int) and not isinstance(value, bool) else None

    @property
    def replacement(self) -> Optional[str]:
        """The model to use instead; ``None`` when none is named or it is no longer on sale."""
        value = (self.details or {}).get("replacement")
        return value if isinstance(value, str) else None


class ConflictError(APIError):
    """409 ``conflict_error``: the first request with this Idempotency-Key is still running
    (``request_in_progress``, retried automatically), or the task can no longer be canceled."""


class TaskNotCancellableError(ConflictError):
    """409 ``task_not_cancellable``: the task has started (``processing``) or finished and can no
    longer be canceled; it is not affected. Only a ``queued`` task can be canceled. Never retried."""


class UnprocessableEntityError(APIError):
    """422."""


class IdempotencyKeyReusedError(UnprocessableEntityError):
    """422 ``idempotency_key_reused``: the key was used with a different body."""


class ContentRejectedError(UnprocessableEntityError):
    """422 ``content_rejected``: refused by content rules or the model safety policy."""


class InputUnprocessableError(UnprocessableEntityError):
    """422 ``input_unprocessable``: an input file could not be used."""


class RateLimitError(APIError):
    """429 ``rate_limit_error``: the concurrency pool of a synchronous request is full (or its limit
    is 0: the model is not available to this account), or the API key's own concurrency limit is
    reached (``details`` then names no pool); abuse-protection rate, too many rejections."""


class QueueFullError(RateLimitError):
    """429 ``queue_full``: the task queue of the concurrency pool is full; nothing was created or
    charged. ``details`` names the pool (``category``, ``model``) with ``queued`` and
    ``queue_limit``. Retry after ``retry_after`` seconds, or cancel queued tasks of that pool."""

    details: Dict[str, Any]
    """Always set for ``queue_full``: ``category``, ``model``, ``limit``, ``in_use``, ``queued``,
    ``queue_limit``."""

    def __init__(self, message: str, *, details: Optional[Dict[str, Any]] = None, **kwargs: Any) -> None:
        super().__init__(message, **kwargs)
        self.details = details if details is not None else {}


class ServerError(APIError):
    """5xx ``api_error``."""


class InternalServerError(ServerError):
    """500 ``internal_error``."""


class GenerationFailedError(ServerError):
    """502 ``generation_failed``: nothing was charged."""


class ServiceUnavailableError(ServerError):
    """503 ``service_unavailable``: retry after ``retry_after`` seconds."""


class GatewayTimeoutError(ServerError):
    """504 ``timeout``: the synchronous request timed out and was refunded."""


class APIConnectionError(VberError):
    """The connection failed, or was lost before the whole response was read."""

    def _outcome_unknown(self) -> bool:
        return True


class APITimeoutError(APIConnectionError):
    """The connection or the response stalled for longer than the configured timeout."""


class WaitTimeoutError(VberError):
    """``tasks.wait()`` / ``tasks.run()`` gave up before the task was terminal. The task carries on
    (running, or waiting in its queue); ``task`` is the last state seen. A ``queued`` task can still
    be canceled free of charge. When no poll of a wait by ID was answered, ``task`` has only its
    ``id`` and ``__cause__`` is the last poll's error."""

    def __init__(self, task: "Task") -> None:
        pos = getattr(task, "queue_position", None)
        where = f"queued (position {pos})" if task.status == "queued" and pos is not None else task.status
        super().__init__(
            f"task {task.id} is still {where} after the wait timeout" if where else f"no state of task {task.id} was received within the wait timeout"
        )
        self.task = task
        self.task_id = task.id


class TaskFailedError(VberError):
    """``tasks.run()`` ended ``failed`` or ``canceled``; any charge is on ``task.cost``. ``code`` is
    the task's error code, e.g. ``queue_timeout`` for a task that never started (not charged)."""

    def __init__(self, task: "Task") -> None:
        err = task.error
        super().__init__(f"task {task.id} {task.status}: {err.code}: {err.message}" if err else f"task {task.id} {task.status}")
        self.task = task
        self.task_id = task.id
        self.code = err.code if err else None
        self.type = err.type if err else None
        self.param = err.param if err else None


class DownloadError(VberError):
    """``tasks.download_all()`` could not save every file. The others are complete on disk (``saved``);
    ``failed`` pairs each missing file with its error. Call it again to fetch only those."""

    def __init__(self, task_id: str, saved: List[SavedFile], failed: List[Tuple[OutputFile, Exception]]) -> None:
        names = "; ".join(f"{f.filename}: {e}" for f, e in failed[:3]) + (f"; and {len(failed) - 3} more" if len(failed) > 3 else "")
        super().__init__(f"{len(failed)} of {len(saved) + len(failed)} files of task {task_id} were not saved ({names}); call again to fetch only what is missing")
        self.task_id = task_id
        self.saved = saved
        self.failed = failed


class FileRejectedError(VberError):
    """An uploaded file failed validation (``status == "rejected"``)."""


class WebhookVerificationError(VberError):
    """A webhook signature is missing, malformed, stale or does not match."""


_BY_CODE: Dict[str, Type[APIError]] = {
    "invalid_parameter": BadRequestError,
    "missing_parameter": BadRequestError,
    "unsupported_parameter": BadRequestError,
    "invalid_json": BadRequestError,
    "invalid_api_key": AuthenticationError,
    "revoked_api_key": AuthenticationError,
    "insufficient_balance": BillingError,
    "spend_limit_exceeded": BillingError,
    "max_cost_estimate_exceeded": MaxCostEstimateExceededError,
    "account_restricted": BillingError,
    "account_suspended": PermissionDeniedError,
    "ip_not_allowed": PermissionDeniedError,
    "scope_not_allowed": PermissionDeniedError,
    "model_not_found": NotFoundError,
    "model_retired": ModelRetiredError,
    "resource_not_found": NotFoundError,
    "request_in_progress": ConflictError,
    "task_not_cancellable": TaskNotCancellableError,
    "idempotency_key_reused": IdempotencyKeyReusedError,
    "content_rejected": ContentRejectedError,
    "input_unprocessable": InputUnprocessableError,
    "concurrency_limit_exceeded": RateLimitError,
    "rate_limit_exceeded": RateLimitError,
    "rejection_rate_exceeded": RateLimitError,
    "queue_full": QueueFullError,
    # Only ever the error.code of a task that waited too long in the queue, never an HTTP error.
    "queue_timeout": RateLimitError,
    "internal_error": InternalServerError,
    "generation_failed": GenerationFailedError,
    "service_unavailable": ServiceUnavailableError,
    "timeout": GatewayTimeoutError,
}

_BY_STATUS: Dict[int, Type[APIError]] = {
    400: BadRequestError,
    401: AuthenticationError,
    402: BillingError,
    403: PermissionDeniedError,
    404: NotFoundError,
    409: ConflictError,
    422: UnprocessableEntityError,
    429: RateLimitError,
    500: InternalServerError,
    502: GenerationFailedError,
    503: ServiceUnavailableError,
    504: GatewayTimeoutError,
}


def parse_retry_after(value: Optional[str]) -> Optional[float]:
    """Seconds of a ``Retry-After`` header (delta-seconds or HTTP date)."""
    if not value:
        return None
    try:
        return max(0.0, float(value))
    except ValueError:
        pass
    try:
        at = email.utils.parsedate_to_datetime(value)
    except (TypeError, ValueError):
        return None
    return max(0.0, at.timestamp() - time.time())


def _header(headers: Optional[Mapping[str, str]], name: str) -> Optional[str]:
    if not headers:
        return None
    for k, v in headers.items():
        if k.lower() == name:
            return v
    return None


def make_api_error(status: Optional[int], body: Any, headers: Optional[Mapping[str, str]] = None) -> APIError:
    """The typed error of an error body: platform or Anthropic envelope; class by code, then status."""
    root: Dict[str, Any] = body if isinstance(body, dict) else {}
    err_obj = root.get("error")
    err: Dict[str, Any] = err_obj if isinstance(err_obj, dict) else {}
    code = err.get("code") if isinstance(err.get("code"), str) else None
    cls = (_BY_CODE.get(code) if code else None) or (_BY_STATUS.get(status) if status is not None else None) or APIError
    message = err.get("message")
    if not isinstance(message, str):
        message = body[:500] if isinstance(body, str) and body else (f"HTTP {status}" if status is not None else "the stream ended with an error event")
    details = err.get("details")
    return cls(
        message,
        status=status,
        type=err.get("type"),
        code=code,
        param=err.get("param"),
        request_id=err.get("request_id") or root.get("request_id") or _header(headers, "x-request-id"),
        retry_after=parse_retry_after(_header(headers, "retry-after")),
        details=details if isinstance(details, dict) else None,
        headers=headers,
        body=body,
    )


_URL = re.compile(r"""\s*\bfor\s+"?[a-z][a-z0-9+.-]*://\S*|"?[a-z][a-z0-9+.-]*://\S*|\?\S*""", re.IGNORECASE)


def reason_of(e: BaseException) -> str:
    """The message of an HTTP client's exception without any URL or query string in it: a pre-signed
    URL carries its signature. The original stays on ``__cause__``."""
    return _URL.sub("", str(e)).strip() or type(e).__name__
