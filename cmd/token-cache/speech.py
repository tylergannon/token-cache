"""Offline speech adapter. The caller supplies bounded 16 kHz signed PCM."""

import json
import sys

import numpy as np
from faster_whisper import WhisperModel
from faster_whisper.vad import VadOptions, get_speech_timestamps

model_path, audio_path = sys.argv[1:]
audio = np.fromfile(audio_path, dtype="<i2").astype(np.float32) / 32768
regions = get_speech_timestamps(
    audio,
    VadOptions(threshold=0.2, min_speech_duration_ms=120,
               min_silence_duration_ms=400, speech_pad_ms=100, max_speech_duration_s=30),
)
model = WhisperModel(model_path, device="cpu", compute_type="int8",
                     cpu_threads=2, local_files_only=True)
cues = []
for region in regions:
    start, end = region["start"], region["end"]
    segments, _ = model.transcribe(audio[start:end], condition_on_previous_text=False)
    for segment in segments:
        text = " ".join(segment.text.split())
        begin = round(start / 16 + 1000 * segment.start)
        finish = min(round(end / 16), round(start / 16 + 1000 * segment.end))
        if text and finish > begin:
            cues.append({"startMS": begin, "endMS": finish, "text": text})
print(json.dumps(cues, ensure_ascii=False))
