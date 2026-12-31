"""Official Python SDK for the vber.ai API.

    from vber import Vber

    client = Vber()  # VBER_API_KEY from the environment
    task = client.tasks.run(model="seedance-2-5", input={"prompt": "A red fox running through snow"})
    client.tasks.download_to(task, "fox.mp4")
"""

from ._client import DEFAULT_BASE_URL, AsyncVber, Vber
from ._errors import (
    APIConnectionError,
    APIError,
    APITimeoutError,
    AuthenticationError,
    BadRequestError,
    BillingError,
    ConflictError,
    ContentRejectedError,
    DownloadError,
    FileRejectedError,
    GatewayTimeoutError,
    GenerationFailedError,
    IdempotencyKeyReusedError,
    InputUnprocessableError,
    InternalServerError,
    MaxCostEstimateExceededError,
    ModelRetiredError,
    NotFoundError,
    PermissionDeniedError,
    QueueFullError,
    RateLimitError,
    ServerError,
    ServiceUnavailableError,
    TaskFailedError,
    TaskNotCancellableError,
    VberError,
    UnprocessableEntityError,
    WaitTimeoutError,
    WebhookVerificationError,
    make_api_error,
)
from ._http import BinaryResponse
from ._models import *  # noqa: F403 - the public model types
from ._models import __all__ as _models_all
from ._money import format_usd, to_nano_usd
from ._outputs import OutputFile, SavedFile
from ._pagination import AsyncPage, SyncPage
from ._streaming import AsyncChatCompletionStream, AsyncStream, ChatCompletionStream, ServerSentEvent, SSEDecoder, Stream
from ._version import __version__
from . import _webhooks as webhooks

__all__ = [
    "Vber",
    "AsyncVber",
    "DEFAULT_BASE_URL",
    "BinaryResponse",
    "OutputFile",
    "SavedFile",
    "SyncPage",
    "AsyncPage",
    "Stream",
    "AsyncStream",
    "ChatCompletionStream",
    "AsyncChatCompletionStream",
    "ServerSentEvent",
    "SSEDecoder",
    "webhooks",
    "to_nano_usd",
    "format_usd",
    "make_api_error",
    "VberError",
    "APIError",
    "BadRequestError",
    "AuthenticationError",
    "BillingError",
    "PermissionDeniedError",
    "ModelRetiredError",
    "NotFoundError",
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
    "__version__",
    *_models_all,
]
