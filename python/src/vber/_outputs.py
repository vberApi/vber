"""The result files of a task, read from its ``output``: what each one is and the name to save it under."""

from __future__ import annotations

import mimetypes
import re
import unicodedata
from dataclasses import dataclass
from typing import Any, Dict, List, Optional, Set, Tuple
from urllib.parse import urlsplit

__all__ = ["OutputFile", "SavedFile"]


@dataclass(frozen=True)
class OutputFile:
    """One result file of a task (``task.output_files()``)."""

    url: str
    type: Optional[str]
    """``image``, ``video``, ``audio`` or ``3d``; ``None`` when nothing says."""
    role: Optional[str]
    """What the file is beside the result (``texture``, ``material``, ``layer``, ``preview`` …); ``None``
    for the result itself. New roles can appear."""
    format: Optional[str]
    """The file extension without the dot (``glb``, ``png`` …); ``None`` when nothing says."""
    name: Optional[str]
    """Which one: of a texture ``base_color``, of an animation its name."""
    index: Optional[int]
    """Its place among files of its kind, from 0."""
    content_type: Optional[str]
    """The MIME type of its bytes. It can differ from the extension: a texture keeps the name its model
    refers to, whatever kind of image it holds."""
    size: Optional[int]
    """Its size in bytes."""
    filename: str
    """The name to save it under, unique within the task and safe on every system. Files that refer to
    each other by name (an OBJ, its MTL, the textures) keep the names the API gives them."""


@dataclass(frozen=True)
class SavedFile:
    """A result file on disk (``tasks.download_all``)."""

    file: OutputFile
    path: str
    bytes: int
    skipped: bool
    """It was there already, complete, from an earlier call: nothing was downloaded."""


_MAIN = ("model_url", "model_urls", "video_url", "video_urls")
_STILL = re.compile("thumbnail|last_frame|preview|cover")
_KINDS = (("image", re.compile("thumbnail|frame|preview|cover|image")), ("video", re.compile("video")), ("audio", re.compile("audio")), ("3d", re.compile("model")))
_STEMS = {"3d": "model"}
_UNSAFE = '<>:"|?*\ufffd'
_EXTENSION = re.compile(r"[a-z0-9]{1,10}")
_RESERVED = re.compile(r"(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)", re.IGNORECASE)
_TYPES = {
    "image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif", "image/avif": "avif", "image/svg+xml": "svg",
    "video/mp4": "mp4", "video/webm": "webm", "video/quicktime": "mov",
    "audio/mpeg": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/mp4": "m4a", "audio/ogg": "ogg", "audio/flac": "flac", "audio/aac": "aac",
    "model/gltf-binary": "glb", "model/gltf+json": "gltf", "model/fbx": "fbx", "model/obj": "obj", "model/mtl": "mtl", "model/stl": "stl",
    "model/vnd.usdz+zip": "usdz", "model/3mf": "3mf", "model/ply": "ply", "model/splat": "splat", "application/x-blender": "blend",
    "application/zip": "zip", "application/json": "json", "application/pdf": "pdf",
    "text/plain": "txt", "text/markdown": "md", "text/csv": "csv",
    "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "docx",
    "application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
    "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "xlsx",
}  # fmt: skip


def extension_of_type(content_type: Optional[str]) -> str:
    """``.glb`` for ``model/gltf-binary``; ``""`` for a type that names no format."""
    ext = _TYPES.get((content_type or "").split(";")[0].strip().lower())
    return f".{ext}" if ext else ""


def type_of_name(name: str) -> Optional[str]:
    """The MIME type the API knows a file by, from its extension. The system's own table is asked last:
    it knows few 3D formats and gives some of them (OBJ, STL) another type."""
    ext = name.rpartition(".")[2].lower()
    return next((mime for mime, e in _TYPES.items() if e == ext), None) or mimetypes.guess_type(name)[0]


def _rank(key: str) -> Tuple[int, int, str]:
    # The main artefact first, then the list of every file, the stills last.
    if key in _MAIN:
        return (0, _MAIN.index(key), key)
    return (2 if key == "outputs" else 3 if _STILL.search(key) else 1, 0, key)


def _text(v: Any) -> Optional[str]:
    return v if isinstance(v, str) and v else None


def _count(v: Any) -> Optional[int]:
    return v if isinstance(v, int) and not isinstance(v, bool) and v >= 0 else None


def _extension(v: Any) -> Optional[str]:
    return v.lower() if isinstance(v, str) and _EXTENSION.fullmatch(v.lower()) else None


def _is_url(v: Any) -> bool:
    return isinstance(v, str) and v.lower().startswith(("https://", "http://"))


def _url_extension(url: str) -> Optional[str]:
    last = urlsplit(url).path.rsplit("/", 1)[-1]
    return _extension(last.rsplit(".", 1)[1]) if "." in last else None


def _safe(name: str) -> str:
    """A name the server gave, as one harmless file name: no folder, no hidden file, no device name."""
    # Everything else stays: other files of the result refer to this one by exactly this name.
    last = re.split(r"[/\\]", name)[-1]
    name = "".join("_" if c in _UNSAFE or unicodedata.category(c) in ("Cc", "Cf") else c for c in last)[-240:].lstrip(".- ").rstrip(". ")
    return f"_{name}" if _RESERVED.match(name) else name


def _slug(v: str) -> str:
    return re.sub(r"[^A-Za-z0-9]+", "-", v)[:60].strip("-")


def _unique(name: str, taken: Set[str]) -> str:
    stem, dot, ext = name.rpartition(".")
    if not stem:
        stem, dot, ext = name, "", ""
    out, n = name, 2
    while out.lower() in taken:  # file systems that ignore case
        out, n = f"{stem}-{n}{dot}{ext}", n + 1
    taken.add(out.lower())
    return out


def output_files(output: Any) -> List[OutputFile]:
    """Every file of a task output, each URL once: the main artefact first, stills named only there last."""
    root = output if isinstance(output, dict) else {}
    listed: Dict[str, Dict[str, Any]] = {}
    entries = root.get("outputs")
    for entry in entries if isinstance(entries, list) else []:
        if isinstance(entry, dict) and _is_url(entry.get("url")):
            listed.setdefault(entry["url"], entry)

    named = root.get("model_urls")
    formats = {url: format for format, url in named.items() if isinstance(url, str)} if isinstance(named, dict) else {}

    found: Dict[str, Dict[str, Any]] = {}

    def add(url: str, member: str) -> None:
        if url in found:
            return
        info = dict(listed.get(url, {}))
        if url not in listed:
            info["type"] = next((kind for kind, pattern in _KINDS if pattern.search(member)), None)
            info["role"] = next((role for role in ("last_frame", "thumbnail") if role in member), None)
        info["format"] = info.get("format") or formats.get(url)
        found[url] = info

    def walk(v: Any, member: str) -> None:
        if _is_url(v):
            add(v, member)
        elif isinstance(v, list):
            for x in v:
                walk(x, member)
        elif isinstance(v, dict):
            for k in sorted((k for k in v if k not in ("text", "description")), key=_rank):
                walk(v[k], member or k)

    walk(root, "")

    taken: Set[str] = set()
    names: Dict[str, str] = {}
    # The names the API gives come first: the files that use them refer to each other.
    for url, info in found.items():
        given = _safe(info["filename"]) if isinstance(info.get("filename"), str) else ""
        if given:
            names[url] = _unique(given, taken)
    files = []
    for url, info in found.items():
        kind, role, name = _text(info.get("type")), _text(info.get("role")), _text(info.get("name"))
        index, content_type = _count(info.get("index")), _text(info.get("content_type"))
        format = _extension(info.get("format")) or _url_extension(url) or extension_of_type(content_type)[1:] or None
        if url not in names:
            parts = [_slug(role or _STEMS.get(kind or "", kind or "")) or "file", _slug(name or ""), str(index + 1) if index is not None else ""]
            names[url] = _unique("-".join(p for p in parts if p) + (f".{format}" if format else ""), taken)
        files.append(OutputFile(url, kind, role, format, name, index, content_type, _count(info.get("size")), names[url]))
    return files
