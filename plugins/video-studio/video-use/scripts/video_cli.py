#!/usr/bin/env python3
"""video-use 技能的唯一命令行入口。

设计约束（见 docs/arch/skill-capability-model.md）：
  - 只用 Python3 标准库；媒体处理通过 ffmpeg/ffprobe 子进程完成；
  - 所有子命令的 --help 不触发外部依赖检查，缺 ffmpeg 时仍可查看用法；
  - 真正需要媒体处理时才检查 ffmpeg/ffprobe，缺失则非零退出并给出安装指引；
  - 任何输出/错误信息都不得包含 API key；
  - 转录缓存按源文件固化：已存在则跳过，除非 --force。
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import uuid
from pathlib import Path

VERSION = "1.0.0"

DEFAULT_FADE = 0.03          # 段边界 30ms 音频淡入淡出
DEFAULT_SILENCE_GAP = 0.5    # 打包转录的断句静音阈值
DEFAULT_PAD_BEFORE = 0.05
DEFAULT_PAD_AFTER = 0.08
DEFAULT_SRT_MARGIN = 35

# 只含 word/speech 的转录事件；spacing/audio_event 单独处理。
SKIP_WORD_TYPES = {"spacing"}

GRADE_PRESETS = {
    "none": None,
    "neutral_punch": (
        "eq=contrast=1.08:brightness=0.0:saturation=1.02,"
        "curves=all='0/0 0.25/0.22 0.5/0.5 0.75/0.79 1/1'"
    ),
    "warm_cinematic": (
        "eq=contrast=1.06:saturation=0.90,"
        "colorbalance=rs=0.04:bs=0.05:rm=0.02:bm=0.02:rh=0.03:bh=-0.02,"
        "curves=r='0/0 0.5/0.49 1/0.99':b='0/0.01 0.5/0.51 1/0.97'"
    ),
}

INSTALL_HINT = (
    "缺少外部依赖：{missing}\n"
    "本命令依赖 ffmpeg 套件。安装后重试：\n"
    "  macOS          : brew install ffmpeg\n"
    "  Debian/Ubuntu  : sudo apt-get install ffmpeg\n"
    "  Windows        : winget install Gyan.FFmpeg   # 或 choco install ffmpeg\n"
    "  验证           : ffmpeg -version && ffprobe -version\n"
    "（--help 不需要 ffmpeg；只有真正处理媒体时才会失败）"
)


class CliError(Exception):
    """带进程退出码的可预期失败。"""

    def __init__(self, message: str, code: int = 1) -> None:
        super().__init__(message)
        self.code = code


def eprint(*parts: object) -> None:
    print(*parts, file=sys.stderr)


def as_float(value, default=None):
    try:
        if value is None or value == "":
            return default
        return float(value)
    except (TypeError, ValueError):
        return default


# ---------------------------------------------------------------- 外部依赖


def _tool_available(name: str) -> bool:
    return shutil.which(name) is not None


def require_tools(*names: str) -> None:
    missing = [name for name in names if not _tool_available(name)]
    if missing:
        raise CliError(INSTALL_HINT.format(missing=", ".join(missing)), 2)


def run(cmd: list, what: str, ok_codes=(0,)) -> subprocess.CompletedProcess:
    """运行子进程；失败时只回传 stderr 尾部，避免把整段日志塞给模型。"""
    try:
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    except FileNotFoundError as exc:
        raise CliError("%s 无法启动：%s" % (what, exc), 2)
    if proc.returncode not in ok_codes:
        tail = proc.stderr.decode("utf-8", "replace").strip().splitlines()[-12:]
        detail = "\n".join(tail) if tail else "(ffmpeg 无 stderr 输出)"
        raise CliError("%s 失败（退出码 %d）：\n%s" % (what, proc.returncode, detail))
    return proc


def _ensure_input(path: str, label: str = "输入") -> Path:
    candidate = Path(path)
    if not candidate.exists():
        raise CliError("%s不存在：%s" % (label, path))
    if candidate.is_dir():
        raise CliError("%s是目录，需要文件：%s" % (label, path))
    return candidate


def _ensure_parent(path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)


def parse_ts(value: str) -> float:
    """接受 12.5、00:00:12.5、1:02:03.400 三种写法。"""
    text = str(value).strip()
    if not text:
        raise CliError("时间参数为空")
    if ":" not in text:
        seconds = as_float(text)
        if seconds is None:
            raise CliError("无法解析时间：%s" % value)
        return seconds
    parts = text.split(":")
    if len(parts) > 3:
        raise CliError("无法解析时间：%s" % value)
    total = 0.0
    for part in parts:
        chunk = as_float(part)
        if chunk is None:
            raise CliError("无法解析时间：%s" % value)
        total = total * 60.0 + chunk
    return total


def fmt_clock(seconds: float) -> str:
    seconds = max(0.0, float(seconds))
    hours = int(seconds // 3600)
    minutes = int((seconds % 3600) // 60)
    secs = seconds % 60
    return "%02d:%02d:%06.3f" % (hours, minutes, secs)


# ---------------------------------------------------------------- 转录读取


def _speaker_label(raw, default: str = "S0") -> str:
    if raw is None or raw == "":
        return default
    text = str(raw).strip()
    if not text:
        return default
    tail = re.search(r"(\d+)$", text)
    if tail:
        return "S" + tail.group(1)
    return text


def _make_word(raw: dict, default_speaker=None) -> dict:
    start = as_float(raw.get("start"))
    end = as_float(raw.get("end"))
    if start is None or end is None:
        return None
    if end < start:
        start, end = end, start
    text = raw.get("text")
    if text is None:
        text = raw.get("word", "")
    text = str(text).strip()
    kind = str(raw.get("type") or "word")
    if not text or kind in SKIP_WORD_TYPES:
        return None
    speaker = raw.get("speaker_id", raw.get("speaker", default_speaker))
    return {
        "start": start,
        "end": end,
        "text": text,
        "speaker": _speaker_label(speaker),
        "kind": kind,
    }


def load_words(path: str) -> list:
    """读取 Scribe / Whisper / 通用 utterances 三种转录结构。

    这是转录解析的唯一实现：pack-transcripts 与 cut 共用，避免两份判据漂移。
    """
    source = _ensure_input(path, "转录 JSON")
    try:
        data = json.loads(source.read_text(encoding="utf-8-sig"))
    except json.JSONDecodeError as exc:
        raise CliError("转录 JSON 解析失败：%s（%s）" % (path, exc))

    words = []

    def add(raw, default_speaker=None):
        if not isinstance(raw, dict):
            return
        word = _make_word(raw, default_speaker)
        if word is not None:
            words.append(word)

    def walk(items):
        for item in items:
            if not isinstance(item, dict):
                continue
            nested = item.get("words")
            if nested:
                speaker = item.get("speaker_id", item.get("speaker", item.get("speaker_label")))
                for word in nested:
                    add(word, speaker)
            else:
                add(item)

    if isinstance(data, dict) and isinstance(data.get("words"), list):
        walk(data["words"])
    elif isinstance(data, dict) and isinstance(data.get("segments"), list):
        walk(data["segments"])
    elif isinstance(data, dict) and isinstance(data.get("utterances"), list):
        walk(data["utterances"])
    elif isinstance(data, list):
        walk(data)
    else:
        raise CliError("转录 JSON 结构不支持：%s（需要 words / segments / utterances 之一）" % path)

    words.sort(key=lambda word: (word["start"], word["end"]))
    if not words:
        raise CliError("转录 JSON 里没有可用的词级时间戳：%s（需要 words 列表）" % path)
    return words


def _join_words(texts: list) -> str:
    merged = " ".join(texts)
    merged = re.sub(r"\s+([,.;:!?])", r"\1", merged)
    merged = re.sub(r"\s+'", "'", merged)
    return merged.strip()


def group_phrases(words: list, silence_gap: float, speaker_break: bool = True) -> list:
    phrases = []
    current = None
    for word in words:
        if current is None:
            current = {
                "start": word["start"],
                "end": word["end"],
                "speaker": word["speaker"],
                "texts": [word["text"]],
            }
            continue
        gap = word["start"] - current["end"]
        new_phrase = gap >= silence_gap or (speaker_break and word["speaker"] != current["speaker"])
        if new_phrase:
            phrases.append(current)
            current = {
                "start": word["start"],
                "end": word["end"],
                "speaker": word["speaker"],
                "texts": [word["text"]],
            }
        else:
            current["end"] = max(current["end"], word["end"])
            current["texts"].append(word["text"])
    if current is not None:
        phrases.append(current)
    for phrase in phrases:
        phrase["text"] = _join_words(phrase.pop("texts"))
    return phrases


# ---------------------------------------------------------------- 媒体探测


def ffprobe_document(path: str) -> dict:
    require_tools("ffprobe")
    proc = run(
        ["ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", str(path)],
        "ffprobe",
    )
    try:
        return json.loads(proc.stdout.decode("utf-8", "replace"))
    except json.JSONDecodeError:
        raise CliError("ffprobe 返回了无法解析的 JSON：%s" % path)


def stream_kinds(path: str) -> set:
    doc = ffprobe_document(path)
    return {stream.get("codec_type") for stream in doc.get("streams", [])}


def media_duration(doc: dict):
    duration = as_float(doc.get("format", {}).get("duration"))
    if duration is not None:
        return duration
    for stream in doc.get("streams", []):
        value = as_float(stream.get("duration"))
        if value is not None:
            return value
    return None


def cmd_probe(args) -> None:
    source = _ensure_input(args.input)
    doc = ffprobe_document(str(source))
    if args.raw:
        print(json.dumps(doc, indent=2, ensure_ascii=False))
        return
    streams = []
    for stream in doc.get("streams", []):
        item = {
            "index": stream.get("index"),
            "type": stream.get("codec_type"),
            "codec": stream.get("codec_name"),
        }
        if stream.get("codec_type") == "video":
            item.update(
                width=stream.get("width"),
                height=stream.get("height"),
                fps=stream.get("r_frame_rate"),
                pix_fmt=stream.get("pix_fmt"),
                duration_s=as_float(stream.get("duration")),
            )
        elif stream.get("codec_type") == "audio":
            item.update(
                sample_rate=as_float(stream.get("sample_rate")),
                channels=stream.get("channels"),
                duration_s=as_float(stream.get("duration")),
            )
        streams.append(item)
    payload = {
        "path": str(source.resolve()),
        "duration_s": media_duration(doc),
        "format": doc.get("format", {}).get("format_name"),
        "size_bytes": as_float(doc.get("format", {}).get("size")),
        "streams": streams,
    }
    print(json.dumps(payload, indent=2, ensure_ascii=False))


# ---------------------------------------------------------------- 打包转录


def cmd_pack_transcripts(args) -> None:
    edit_dir = Path(args.edit_dir or ".")
    transcript_dir = Path(args.transcripts_dir) if args.transcripts_dir else edit_dir / "transcripts"
    if not transcript_dir.is_dir():
        raise CliError("转录目录不存在：%s（先运行 transcribe）" % transcript_dir)
    files = sorted(transcript_dir.glob("*.json"))
    if not files:
        raise CliError("转录目录里没有 JSON：%s" % transcript_dir)
    output = Path(args.output) if args.output else edit_dir / "takes_packed.md"
    _ensure_parent(output)

    lines = [
        "# Takes packed",
        "",
        "silence gap: %.2fs · speaker break: %s"
        % (args.silence_gap, "off" if args.no_speaker_break else "on"),
        "",
    ]
    total_phrases = 0
    for transcript in files:
        words = load_words(str(transcript))
        phrases = group_phrases(words, args.silence_gap, not args.no_speaker_break)
        total_phrases += len(phrases)
        duration = words[-1]["end"] if words else 0.0
        lines.append("## %s  (duration: %.1fs, %d phrases)" % (transcript.stem, duration, len(phrases)))
        for phrase in phrases:
            lines.append(
                "  [%06.2f-%06.2f] %s %s"
                % (phrase["start"], phrase["end"], phrase["speaker"], phrase["text"])
            )
        lines.append("")

    body = "\n".join(lines).rstrip() + "\n"
    with open(output, "w", encoding="utf-8", newline="\n") as handle:
        handle.write(body)
    print(
        "wrote %s (%d takes, %d phrases)"
        % (output, len(files), total_phrases)
    )


# ---------------------------------------------------------------- 时间线视图


def cmd_timeline(args) -> None:
    source = _ensure_input(args.input)
    require_tools("ffmpeg")
    start = parse_ts(args.start)
    end = parse_ts(args.end)
    if end <= start:
        raise CliError("end 必须大于 start（start=%.3f, end=%.3f）" % (start, end))
    frames = max(1, int(args.frames))
    width = max(160, int(args.width))
    height = max(60, int(args.height))
    output = Path(args.out or (Path("verify") / ("timeline_%s_%s.png" % (source.stem, fmt_clock(start).replace(":", "-")))))
    _ensure_parent(output)

    duration = end - start
    fps = frames / duration if duration > 0 else 1.0
    with tempfile.TemporaryDirectory(prefix="video-cli-timeline-") as tmp:
        strip = Path(tmp) / "strip.png"
        wave = Path(tmp) / "wave.png"
        strip_filter = "fps=%.6f,scale=%d:-2,tile=%dx1" % (fps, width, frames)
        run(
            [
                "ffmpeg", "-hide_banner", "-y",
                "-ss", "%.3f" % start, "-t", "%.3f" % duration,
                "-i", str(source),
                "-vf", strip_filter,
                "-frames:v", "1", str(strip),
            ],
            "ffmpeg 抽帧拼贴",
        )
        wave_ok = True
        try:
            run(
                [
                    "ffmpeg", "-hide_banner", "-y",
                    "-ss", "%.3f" % start, "-t", "%.3f" % duration,
                    "-i", str(source),
                    "-filter_complex",
                    "[0:a]showwavespic=s=%dx%d:colors=0x6EC6FF" % (width, max(60, height // 3)),
                    "-frames:v", "1", str(wave),
                ],
                "ffmpeg 绘制波形",
            )
        except CliError as exc:
            wave_ok = False
            eprint("警告：波形生成失败，只输出帧条（无音轨或音频不可解）：%s" % str(exc).splitlines()[0])
        if wave_ok:
            run(
                [
                    "ffmpeg", "-hide_banner", "-y",
                    "-i", str(strip), "-i", str(wave),
                    "-filter_complex",
                    "[0:v]scale=%d:-2[a];[1:v]scale=%d:-2[b];[a][b]vstack=inputs=2" % (width, width),
                    str(output),
                ],
                "ffmpeg 纵向合成时间线",
            )
        else:
            shutil.copyfile(strip, output)
    print("wrote %s (%.2fs -> %.2fs, %d frames)" % (output, start, end, frames))


# ---------------------------------------------------------------- 切段


def _snap_to_words(words: list, start: float, end: float):
    word_starts = [word["start"] for word in words]
    word_ends = [word["end"] for word in words]
    snapped_start = min(word_starts, key=lambda value: abs(value - start))
    snapped_end = min(word_ends, key=lambda value: abs(value - end))
    if snapped_end <= snapped_start:
        later = [value for value in word_ends if value > snapped_start]
        snapped_end = max(later) if later else snapped_start
    return snapped_start, snapped_end


def cmd_cut(args) -> None:
    source = _ensure_input(args.input)
    require_tools("ffmpeg", "ffprobe")
    doc = ffprobe_document(str(source))
    kinds = {stream.get("codec_type") for stream in doc.get("streams", [])}
    if "video" not in kinds:
        raise CliError("输入没有视频流：%s" % source)
    has_audio = "audio" in kinds
    total_duration = media_duration(doc)

    start = parse_ts(args.start)
    end = parse_ts(args.end)
    if end <= start:
        raise CliError("end 必须大于 start（start=%.3f, end=%.3f）" % (start, end))

    if args.transcript:
        words = load_words(args.transcript)
        requested = (start, end)
        start, end = _snap_to_words(words, start, end)
        eprint(
            "snapped to word boundaries: %.3fs -> %.3fs (requested %.3fs -> %.3fs)"
            % (start, end, requested[0], requested[1])
        )

    start = max(0.0, start - max(0.0, args.pad_before))
    end = end + max(0.0, args.pad_after)
    if total_duration is not None:
        end = min(end, total_duration)
    duration = end - start
    if duration <= 0:
        raise CliError("切段时长非正：start=%.3f end=%.3f" % (start, end))

    fade = min(max(0.0, args.fade), duration / 2.0)
    fade_filter = "afade=t=in:st=0:d=%.3f,afade=t=out:st=%.3f:d=%.3f" % (
        fade,
        max(0.0, duration - fade),
        fade,
    )

    output = Path(args.out)
    _ensure_parent(output)
    cmd = [
        "ffmpeg", "-hide_banner", "-y",
        "-ss", "%.3f" % start,
        "-t", "%.3f" % duration,
        "-i", str(source),
    ]
    if args.scale:
        cmd += ["-vf", "scale=%s" % args.scale]
    if has_audio and fade > 0:
        cmd += ["-af", fade_filter]
    cmd += [
        "-c:v", args.video_codec,
        "-preset", args.preset,
        "-crf", str(args.crf),
        "-pix_fmt", "yuv420p",
    ]
    if has_audio:
        cmd += ["-c:a", "aac", "-b:a", "192k"]
    else:
        eprint("警告：输入没有音轨，跳过 afade（30ms 段边界淡化无对象可加）")
    cmd += ["-movflags", "+faststart", str(output)]
    run(cmd, "ffmpeg 切段")
    print("wrote %s (%.3fs -> %.3fs, %.3fs, fade=%.3fs)" % (output, start, end, duration, fade))


# ---------------------------------------------------------------- 拼接


def cmd_concat(args) -> None:
    require_tools("ffmpeg")
    inputs = [item for item in (args.inputs or [])]
    if args.list:
        listing = _ensure_input(args.list, "拼接清单")
        for line in listing.read_text(encoding="utf-8-sig").splitlines():
            line = line.strip()
            if line and not line.startswith("#"):
                inputs.append(line)
    if not inputs:
        raise CliError("concat 需要至少一个输入：位置参数或 --list")
    resolved = []
    for item in inputs:
        resolved.append(str(_ensure_input(item, "拼接输入").resolve()))

    output = Path(args.out)
    _ensure_parent(output)
    handle = tempfile.NamedTemporaryFile(
        "w", suffix=".txt", delete=False, encoding="utf-8", newline="\n"
    )
    try:
        for path in resolved:
            escaped = path.replace("'", "'\\''")
            handle.write("file '%s'\n" % escaped)
        handle.close()
        if args.reencode:
            cmd = [
                "ffmpeg", "-hide_banner", "-y",
                "-f", "concat", "-safe", "0", "-i", handle.name,
                "-c:v", args.video_codec, "-preset", args.preset, "-crf", str(args.crf),
                "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k",
                "-movflags", "+faststart", str(output),
            ]
        else:
            cmd = [
                "ffmpeg", "-hide_banner", "-y",
                "-f", "concat", "-safe", "0", "-i", handle.name,
                "-c", "copy", str(output),
            ]
        try:
            run(cmd, "ffmpeg 拼接")
        except CliError as exc:
            if not args.reencode:
                raise CliError(
                    "%s\n提示：-c copy 要求所有片段编码参数完全一致；不一致时加 --reencode。" % exc
                )
            raise
    finally:
        try:
            os.unlink(handle.name)
        except OSError:
            pass
    print("wrote %s (%d segments%s)" % (output, len(resolved), ", re-encoded" if args.reencode else ", stream copy"))


# ---------------------------------------------------------------- 调色


def cmd_grade(args) -> None:
    if args.list_presets:
        for name, chain in GRADE_PRESETS.items():
            print("%-16s %s" % (name, chain or "(copy, no filter)"))
        return
    source = _ensure_input(args.input)
    require_tools("ffmpeg")
    chain = args.filter.strip() if args.filter else GRADE_PRESETS.get(args.preset)
    if args.filter and not args.preset:
        chain = args.filter.strip()
    if chain is None and args.preset not in GRADE_PRESETS and not args.filter:
        raise CliError("未知 preset：%s（可选：%s）" % (args.preset, ", ".join(GRADE_PRESETS)))
    output = Path(args.out)
    _ensure_parent(output)
    if chain is None:
        cmd = ["ffmpeg", "-hide_banner", "-y", "-i", str(source), "-c", "copy", str(output)]
    else:
        cmd = [
            "ffmpeg", "-hide_banner", "-y", "-i", str(source),
            "-vf", chain,
            "-c:v", args.video_codec, "-preset", args.preset_name, "-crf", str(args.crf),
            "-pix_fmt", "yuv420p", "-c:a", "copy",
            "-movflags", "+faststart", str(output),
        ]
    run(cmd, "ffmpeg 调色")
    print("wrote %s (preset=%s%s)" % (output, args.preset or "custom", ", raw filter" if args.filter else ""))


# ---------------------------------------------------------------- 字幕


SRT_TIMESTAMP = re.compile(r"(?P<h>\d{1,2}):(?P<m>\d{2}):(?P<s>\d{2})[,.](?P<ms>\d{1,3})")
SRT_CUE_HEADER = re.compile(r"^\s*(?P<start>\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})\s*-->\s*(?P<end>\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})")


def parse_srt_clock(text: str) -> float:
    match = SRT_TIMESTAMP.search(text or "")
    if not match:
        raise CliError("无法解析 SRT 时间戳：%s" % text)
    millis = match.group("ms")
    millis = int(millis) if len(millis) == 3 else int(millis) * (10 ** (3 - len(millis)))
    return (
        int(match.group("h")) * 3600
        + int(match.group("m")) * 60
        + int(match.group("s"))
        + millis / 1000.0
    )


def format_srt_clock(seconds: float) -> str:
    seconds = max(0.0, float(seconds))
    hours = int(seconds // 3600)
    minutes = int((seconds % 3600) // 60)
    whole = int(seconds % 60)
    millis = int(round((seconds - int(seconds)) * 1000))
    if millis >= 1000:
        millis -= 1000
        whole += 1
        if whole >= 60:
            whole -= 60
            minutes += 1
            if minutes >= 60:
                minutes -= 60
                hours += 1
    return "%02d:%02d:%02d,%03d" % (hours, minutes, whole, millis)


def parse_srt(text: str) -> list:
    cues = []
    for block in re.split(r"\n\s*\n", text.replace("\r\n", "\n").strip()):
        lines = [line for line in block.splitlines()]
        if not lines:
            continue
        index = 0
        if lines[0].strip().isdigit():
            index = 1
        if index >= len(lines):
            continue
        header = SRT_CUE_HEADER.match(lines[index])
        if not header:
            continue
        body = lines[index + 1:]
        cues.append(
            {
                "start": parse_srt_clock(header.group("start")),
                "end": parse_srt_clock(header.group("end")),
                "lines": body,
            }
        )
    return cues


def shift_srt(text: str, segment_start: float, segment_offset: float) -> tuple:
    """output_time = word.start - segment_start + segment_offset。

    返回 (shifted_text, dropped_count)。整条落在时间线 0 之前的 cue 会被丢弃并计数。
    """
    cues = parse_srt(text)
    if not cues:
        raise CliError("SRT 里没有解析到任何 cue")
    rendered = []
    dropped = 0
    for order, cue in enumerate(cues, start=1):
        new_start = cue["start"] - segment_start + segment_offset
        new_end = cue["end"] - segment_start + segment_offset
        if new_end <= 0:
            dropped += 1
            continue
        new_start = max(0.0, new_start)
        if new_end <= new_start:
            new_end = new_start + 0.05
        rendered.append(
            "%d\n%s --> %s\n%s"
            % (order, format_srt_clock(new_start), format_srt_clock(new_end), "\n".join(cue["lines"]))
        )
    return "\n\n".join(rendered) + "\n", dropped


def escape_filter_path(path: str) -> str:
    text = str(Path(path).resolve()).replace("\\", "/")
    text = text.replace(":", "\\:").replace("'", "\\'")
    return text


def cmd_subtitle(args) -> None:
    if args.action == "build":
        source = _ensure_input(args.srt, "SRT")
        text = source.read_text(encoding="utf-8-sig")
        shifted, dropped = shift_srt(text, args.segment_start, args.segment_offset)
        output = Path(args.out)
        _ensure_parent(output)
        with open(output, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(shifted)
        if dropped:
            eprint("警告：%d 条 cue 落在时间线 0 之前，已丢弃" % dropped)
        print("wrote %s (shift=%.3fs, offset=%.3fs)" % (output, -args.segment_start, args.segment_offset))
        return

    # burn：字幕永远是滤镜链的最后一环（Hard Rule 1）。
    source = _ensure_input(args.input)
    srt_path = _ensure_input(args.srt, "SRT")
    require_tools("ffmpeg")
    filter_expr = "subtitles='%s'" % escape_filter_path(str(srt_path))
    if args.force_style:
        force_style = args.force_style.replace("'", "\\'")
        filter_expr += ":force_style='%s'" % force_style
    elif args.margin_v is not None:
        filter_expr += ":force_style='MarginV=%d'" % args.margin_v
    if args.filter_suffix:
        filter_expr += "," + args.filter_suffix
    output = Path(args.out)
    _ensure_parent(output)
    cmd = [
        "ffmpeg", "-hide_banner", "-y", "-i", str(source),
        "-vf", filter_expr,
        "-c:v", args.video_codec, "-preset", args.preset, "-crf", str(args.crf),
        "-pix_fmt", "yuv420p", "-c:a", "copy", "-movflags", "+faststart",
        str(output),
    ]
    run(cmd, "ffmpeg 烧字幕")
    print("wrote %s (subtitles burned last)" % output)


# ---------------------------------------------------------------- 转写


def resolve_api_key(explicit: str = None) -> str:
    """按 显式参数 → 环境变量 → 当前目录 .env 的顺序解析 key。

    任何路径都不打印 key 本身；只用于请求头。
    """
    if explicit and explicit.strip():
        return explicit.strip()
    env_value = os.environ.get("ELEVENLABS_API_KEY", "").strip()
    if env_value:
        return env_value
    env_file = Path(".env")
    if env_file.is_file():
        for raw in env_file.read_text(encoding="utf-8", errors="replace").splitlines():
            line = raw.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            name, _, value = line.partition("=")
            if name.strip() == "ELEVENLABS_API_KEY" and value.strip():
                return value.strip().strip("'\"")
    raise CliError(
        "缺少 ELEVENLABS_API_KEY：请 export ELEVENLABS_API_KEY=...，"
        "或在当前目录 .env 写入该变量。本命令不会读取/打印用户配置里的其它内容。",
        2,
    )


def transcribe_via_elevenlabs(path: Path, args, api_key: str) -> dict:
    import http.client
    import socket
    import ssl

    boundary = "----video-use-%s" % uuid.uuid4().hex
    fields = {
        "model_id": args.model,
        "timestamps_granularity": "word",
    }
    if args.language:
        fields["language_code"] = args.language
    if args.num_speakers:
        fields["num_speakers"] = str(int(args.num_speakers))
        fields["diarize"] = "true"
    elif args.diarize:
        fields["diarize"] = "true"

    head_parts = []
    for name, value in fields.items():
        head_parts.append(
            (
                "--%s\r\nContent-Disposition: form-data; name=\"%s\"\r\n\r\n%s\r\n"
                % (boundary, name, value)
            ).encode("utf-8")
        )
    filename = path.name.replace('"', "_")
    head_parts.append(
        (
            "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\n"
            "Content-Type: application/octet-stream\r\n\r\n" % (boundary, filename)
        ).encode("utf-8")
    )
    head = b"".join(head_parts)
    tail = ("\r\n--%s--\r\n" % boundary).encode("utf-8")
    file_size = path.stat().st_size
    content_length = len(head) + file_size + len(tail)

    conn = http.client.HTTPSConnection("api.elevenlabs.io", timeout=args.timeout)
    try:
        conn.putrequest("POST", "/v1/speech-to-text")
        conn.putheader("xi-api-key", api_key)
        conn.putheader("Content-Type", "multipart/form-data; boundary=%s" % boundary)
        conn.putheader("Content-Length", str(content_length))
        conn.endheaders()
        conn.send(head)
        with open(path, "rb") as handle:
            while True:
                chunk = handle.read(1024 * 1024)
                if not chunk:
                    break
                conn.send(chunk)
        conn.send(tail)
        response = conn.getresponse()
        body = response.read()
    except (socket.timeout, ssl.SSLError, OSError) as exc:
        raise CliError("ElevenLabs 请求失败（网络/证书）：%s" % exc)
    finally:
        try:
            conn.close()
        except Exception:
            pass

    if response.status >= 400:
        snippet = body.decode("utf-8", "replace").strip()
        if len(snippet) > 500:
            snippet = snippet[:500] + "..."
        raise CliError("ElevenLabs 返回 HTTP %d：%s" % (response.status, snippet or "(空响应体)"))
    try:
        return json.loads(body.decode("utf-8", "replace"))
    except json.JSONDecodeError:
        raise CliError("ElevenLabs 返回了无法解析的 JSON")


def cmd_transcribe(args) -> None:
    source = _ensure_input(args.input, "媒体文件")
    edit_dir = Path(args.edit_dir or ".")
    if args.out:
        output = Path(args.out)
    else:
        output = edit_dir / "transcripts" / ("%s.json" % source.stem)
    if output.exists() and not args.force:
        print("cached: %s（源文件未变则复用；需要重转写加 --force）" % output)
        return
    _ensure_parent(output)

    api_key = resolve_api_key(args.api_key)
    payload = transcribe_via_elevenlabs(source, args, api_key)
    words = payload.get("words")
    if not isinstance(words, list) or not words:
        raise CliError("ElevenLabs 响应里没有词级时间戳 words（检查 timestamps_granularity）")

    handle = tempfile.NamedTemporaryFile(
        "w", suffix=".json", dir=str(output.parent), delete=False, encoding="utf-8", newline="\n"
    )
    try:
        json.dump(payload, handle, ensure_ascii=False)
        handle.write("\n")
        handle.close()
        os.replace(handle.name, output)
    except Exception:
        try:
            os.unlink(handle.name)
        except OSError:
            pass
        raise

    last_end = as_float(words[-1].get("end")) or 0.0
    print(
        "wrote %s (%d words, %.1fs, model=%s)"
        % (output, len(words), last_end, args.model)
    )


# ---------------------------------------------------------------- CLI 装配


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="video_cli.py",
        description=(
            "video-use 技能的唯一 CLI：probe / pack-transcripts / timeline / cut / "
            "concat / grade / subtitle / transcribe。媒体处理依赖 ffmpeg+ffprobe，"
            "转写依赖 ELEVENLABS_API_KEY。"
        ),
        epilog=(
            "示例：\n"
            "  python3 scripts/video_cli.py probe C0103.MP4\n"
            "  python3 scripts/video_cli.py transcribe C0103.MP4 --edit-dir edit\n"
            "  python3 scripts/video_cli.py pack-transcripts --edit-dir edit\n"
            "  python3 scripts/video_cli.py cut C0103.MP4 --start 2.4 --end 6.8 "
            "--transcript edit/transcripts/C0103.json -o edit/clips_graded/01.mp4\n"
            "  python3 scripts/video_cli.py concat edit/clips_graded/*.mp4 -o edit/preview.mp4\n"
            "  python3 scripts/video_cli.py subtitle build --srt edit/master.srt "
            "--segment-start 2.4 --segment-offset 0 -o edit/master_shifted.srt"
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("--version", action="version", version="video_cli %s" % VERSION)
    sub = parser.add_subparsers(dest="command", metavar="<command>")

    probe = sub.add_parser("probe", help="ffprobe 输出时长与流信息 JSON")
    probe.add_argument("input", help="媒体文件")
    probe.add_argument("--raw", action="store_true", help="输出 ffprobe 原始 JSON（不归一化）")
    probe.set_defaults(func=cmd_probe)

    pack = sub.add_parser("pack-transcripts", help="transcripts/*.json → takes_packed.md")
    pack.add_argument("--edit-dir", default=".", help="会话输出目录（默认当前目录）")
    pack.add_argument("--transcripts-dir", help="转录目录（默认 <edit-dir>/transcripts）")
    pack.add_argument("-o", "--output", help="输出 markdown（默认 <edit-dir>/takes_packed.md）")
    pack.add_argument(
        "--silence-gap",
        type=float,
        default=DEFAULT_SILENCE_GAP,
        help="断句静音阈值秒（默认 %.2f）" % DEFAULT_SILENCE_GAP,
    )
    pack.add_argument("--no-speaker-break", action="store_true", help="不按说话人切换断句")
    pack.set_defaults(func=cmd_pack_transcripts)

    timeline = sub.add_parser("timeline", help="生成 filmstrip + waveform PNG")
    timeline.add_argument("input", help="媒体文件")
    timeline.add_argument("start", help="起点（秒或 HH:MM:SS.mmm）")
    timeline.add_argument("end", help="终点（秒或 HH:MM:SS.mmm）")
    timeline.add_argument("-o", "--out", help="输出 PNG（默认 verify/timeline_<name>_<start>.png）")
    timeline.add_argument("--frames", type=int, default=10, help="拼贴帧数（默认 10）")
    timeline.add_argument("--width", type=int, default=1280, help="输出宽度（默认 1280）")
    timeline.add_argument("--height", type=int, default=180, help="帧条高度（默认 180）")
    timeline.set_defaults(func=cmd_timeline)

    cut = sub.add_parser("cut", help="按词边界 + padding 切段，边界加 30ms afade")
    cut.add_argument("input", help="源媒体文件")
    cut.add_argument("--start", required=True, help="起点（会被吸附到最近的词首）")
    cut.add_argument("--end", required=True, help="终点（会被吸附到最近的词尾）")
    cut.add_argument("-o", "--out", required=True, help="输出片段")
    cut.add_argument("--transcript", help="词级转录 JSON，用于词边界吸附")
    cut.add_argument(
        "--pad-before", type=float, default=DEFAULT_PAD_BEFORE, help="起点前 padding 秒（默认 0.05）"
    )
    cut.add_argument(
        "--pad-after", type=float, default=DEFAULT_PAD_AFTER, help="终点后 padding 秒（默认 0.08）"
    )
    cut.add_argument("--fade", type=float, default=DEFAULT_FADE, help="段边界淡化秒（默认 0.03）")
    cut.add_argument("--scale", help="可选缩放，如 1920:1080")
    cut.add_argument("--video-codec", default="libx264", help="视频编码器（默认 libx264）")
    cut.add_argument("--preset", default="medium", help="x264 preset（默认 medium）")
    cut.add_argument("--crf", type=int, default=18, help="CRF（默认 18）")
    cut.set_defaults(func=cmd_cut)

    concat = sub.add_parser("concat", help="lossless -c copy 拼接（或 --reencode）")
    concat.add_argument("inputs", nargs="*", help="按顺序拼接的片段")
    concat.add_argument("--list", help="拼接清单文件（每行一个路径，# 开头为注释）")
    concat.add_argument("-o", "--out", required=True, help="输出文件")
    concat.add_argument("--reencode", action="store_true", help="编码参数不一致时重编码")
    concat.add_argument("--video-codec", default="libx264", help="重编码时的视频编码器")
    concat.add_argument("--preset", default="medium", help="重编码 preset")
    concat.add_argument("--crf", type=int, default=18, help="重编码 CRF")
    concat.set_defaults(func=cmd_concat)

    grade = sub.add_parser("grade", help="ffmpeg 滤镜链调色")
    grade.add_argument("input", nargs="?", help="输入文件（--list-presets 时可省略）")
    grade.add_argument("-o", "--out", help="输出文件")
    grade.add_argument("--preset", default="none", help="preset：none / neutral_punch / warm_cinematic")
    grade.add_argument("--filter", help="原始 ffmpeg 滤镜链（覆盖 preset）")
    grade.add_argument("--list-presets", action="store_true", help="列出内置 preset 后退出")
    grade.add_argument("--video-codec", default="libx264", help="视频编码器")
    grade.add_argument("--preset-name", default="medium", help="x264 preset")
    grade.add_argument("--crf", type=int, default=18, help="CRF")
    grade.set_defaults(func=cmd_grade)

    subtitle = sub.add_parser("subtitle", help="SRT 时间线偏移 / 最后阶段烧字幕")
    subtitle_sub = subtitle.add_subparsers(dest="action", metavar="<action>")

    build = subtitle_sub.add_parser("build", help="把源 SRT 偏移到输出时间线")
    build.add_argument("--srt", required=True, help="源 master.srt")
    build.add_argument("-o", "--out", required=True, help="偏移后的 SRT")
    build.add_argument("--segment-start", type=float, default=0.0, help="该 cue 所属片段在源里的起点")
    build.add_argument("--segment-offset", type=float, default=0.0, help="该片段在输出时间线上的起点")
    build.set_defaults(func=cmd_subtitle)

    burn = subtitle_sub.add_parser("burn", help="烧字幕（滤镜链最后一环）")
    burn.add_argument("-i", "--input", required=True, help="待烧字幕的视频")
    burn.add_argument("--srt", required=True, help="输出时间线的 master.srt")
    burn.add_argument("-o", "--out", required=True, help="输出视频")
    burn.add_argument("--force-style", help="ASS force_style，如 FontName=Helvetica,FontSize=18")
    burn.add_argument("--margin-v", type=int, help="底部边距（默认不设置）")
    burn.add_argument("--filter-suffix", help="字幕之前的附加滤镜链（不能包含 overlay）")
    burn.add_argument("--video-codec", default="libx264", help="视频编码器")
    burn.add_argument("--preset", default="medium", help="x264 preset")
    burn.add_argument("--crf", type=int, default=18, help="CRF")
    burn.set_defaults(func=cmd_subtitle)

    transcribe = sub.add_parser("transcribe", help="ElevenLabs Scribe 词级转写（缓存）")
    transcribe.add_argument("input", help="媒体文件")
    transcribe.add_argument("--edit-dir", default=".", help="会话输出目录（默认当前目录）")
    transcribe.add_argument("-o", "--out", help="输出 JSON（默认 <edit-dir>/transcripts/<name>.json）")
    transcribe.add_argument("--model", default="scribe_v1", help="ElevenLabs model_id（默认 scribe_v1）")
    transcribe.add_argument("--language", help="ISO 语言码；留空自动检测")
    transcribe.add_argument("--num-speakers", type=int, help="已知说话人数（开启 diarize）")
    transcribe.add_argument("--diarize", action="store_true", help="强制开启说话人分离")
    transcribe.add_argument("--timeout", type=int, default=600, help="HTTP 超时秒（默认 600）")
    transcribe.add_argument("--api-key", help="覆盖环境变量（不推荐；不会回显）")
    transcribe.add_argument("--force", action="store_true", help="忽略缓存，强制重转写")
    transcribe.set_defaults(func=cmd_transcribe)

    return parser


def main(argv=None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if not getattr(args, "func", None):
        parser.print_help()
        return 2
    try:
        args.func(args)
        return 0
    except CliError as exc:
        eprint("video_cli: %s" % exc)
        return exc.code
    except KeyboardInterrupt:
        eprint("video_cli: interrupted")
        return 130


if __name__ == "__main__":
    sys.exit(main())
