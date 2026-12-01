# Third-party notices: listen mode

InkShelfs' listen mode uses the following third-party software and data. None of it is part of `InkShelfs.exe`. All of it is downloaded only when you press **Download** in Settings → Listening, into `%LOCALAPPDATA%\InkShelfs\voices\`:

- **The voice program:** `voicehost-win-x64\`, with `inkshelfs-voice.exe` and `ptts_ffi.dll`. It comes from the InkShelfs GitHub release named in `internal/voicepack/voicehost-win-x64.json`.
- **The voice:** `phonon-31m-en\`, from Gradium's Hugging Face repositories.

Every downloaded file is checked against the SHA-256 pinned in those manifests before it is used.

| Component | Part of | Source | License |
|---|---|---|---|
| **xn-ptts**: Phonon's runtime (`ptts_ffi.dll`) | Voice program | [gradium-ai/xn-ptts](https://github.com/gradium-ai/xn-ptts), commit `45432e0`, built by `build_voice.ps1` | MIT OR Apache-2.0. Copies: `ptts-LICENSE-MIT.txt`, `ptts-LICENSE-APACHE.txt` in the voice program folder |
| **Phonon 31M English**: model weights, tokenizer and configuration | Voice | [gradium/phonon-31m-en](https://huggingface.co/gradium/phonon-31m-en), revision `8f7a37c` | Apache-2.0. Copy: `LICENSE` in the voice folder |
| **Phonon voices**: the 37 English voice files and `voices.jsonl` | Voice | [gradium/phonon-voices](https://huggingface.co/gradium/phonon-voices), revision `0ee1720` | Apache-2.0 |

InkShelfs does not use or ship the Phonon 40m models, which are licensed CC BY-NC 4.0.

The Apache License 2.0 is at <https://www.apache.org/licenses/LICENSE-2.0>. The MIT License text is in the copy listed above.

## Fonts

These are part of InkShelfs on Windows and Android. Both are from [Fontsource](https://fontsource.org) 5.3.0, under the SIL Open Font License 1.1. Each licence is included with its font, in `frontend/ui/fonts`.

| Font | Copyright | License |
|---|---|---|
| **Inter** | 2016 [The Inter Project Authors](https://github.com/rsms/inter) | `Inter-LICENSE.txt` |
| **Newsreader** | 2020 [The Newsreader Project Authors](https://github.com/productiontype/Newsreader) | `Newsreader-LICENSE.txt` |
