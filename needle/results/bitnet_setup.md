# Pinned local BitNet setup

These are the build steps used for this experiment, not a deployment service. Everything is project-local. Original LFM/Needle environments and runtimes are untouched. Exact identities and Debian package hashes are in `bitnet_build.json` and the benchmark manifests.

## Sources and compiler

```sh
# Run from this project's root. Reuse existing matching checkouts instead of overwriting them.
git clone --no-recurse-submodules https://github.com/microsoft/BitNet.git vendor/bitnet
git -C vendor/bitnet checkout 0b341e582afbf9e1011f24744b554c96a3477eb5

# The recursive git fetch stalled here; this pinned source archive was used instead.
curl -L --fail -o /tmp/bitnet-llama.tar.gz \
  https://codeload.github.com/isHuangXin/llama.cpp/tar.gz/390c307752ab78fd8189f359d6954c9ba1be74af
# Verify SHA256 against results/bitnet_build.json before extraction.
mkdir -p vendor/bitnet/3rdparty/llama.cpp
tar -xzf /tmp/bitnet-llama.tar.gz --strip-components=1 -C vendor/bitnet/3rdparty/llama.cpp

# Ubuntu noble packages, unpacked without sudo. Exact .deb versions/hashes recorded.
mkdir -p vendor/llvm18/debs
(cd vendor/llvm18/debs && \
 apt-get download clang-18 libclang-cpp18 libllvm18 libclang-common-18-dev \
   llvm-18-linker-tools libclang1-18 libomp-18-dev libomp5-18 && \
 for p in *.deb; do dpkg-deb -x "$p" ../; done)
```

The installed compiler is Ubuntu Clang 18.1.3 (1ubuntu1). Future apt candidates may differ: use the recorded package versions/hashes for an exact rebuild. The source archive has no submodule Git history, so the binary reports version 0/unknown; pinning/checksumming sources and native artifacts is essential.

## Build

```sh
export LD_LIBRARY_PATH="$PWD/vendor/llvm18/usr/lib/x86_64-linux-gnu:$PWD/vendor/llvm18/usr/lib/llvm-18/lib"
cmake -S vendor/bitnet -B vendor/bitnet/build -G Ninja \
  -DCMAKE_C_COMPILER="$PWD/vendor/llvm18/usr/bin/clang-18" \
  -DCMAKE_CXX_COMPILER="$PWD/vendor/llvm18/usr/bin/clang++-18" \
  -DBITNET_X86_TL2=OFF -DGGML_CUDA=OFF -DGGML_VULKAN=OFF -DGGML_METAL=OFF \
  -DLLAMA_CURL=OFF -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_EXAMPLES=OFF \
  -DLLAMA_BUILD_COMMON=ON -DLLAMA_BUILD_TOOLS=ON -DLLAMA_BUILD_SERVER=ON \
  -DLLAMA_BUILD_UI=OFF -DLLAMA_USE_PREBUILT_UI=OFF \
  -DOpenMP_C_FLAGS=-fopenmp=libomp -DOpenMP_CXX_FLAGS=-fopenmp=libomp \
  -DOpenMP_C_LIB_NAMES=omp -DOpenMP_CXX_LIB_NAMES=omp \
  -DOpenMP_omp_LIBRARY="$PWD/vendor/llvm18/usr/lib/llvm-18/lib/libomp.so"
```

For a fresh build with both UI options disabled from the outset, the embedder can emit an empty UI. The measured build initially attempted the unavailable `b0` asset download and fetched a fallback `latest` UI archive, which lacked `loading.html`. Its generated build dist was retained and the missing file copied from source:

```sh
# Only needed when reusing that populated build dist:
cp vendor/bitnet/3rdparty/llama.cpp/tools/ui/static/loading.html \
  vendor/bitnet/build/3rdparty/llama.cpp/tools/ui/dist/loading.html
cmake --build vendor/bitnet/build --target llama-server -j 2
```

The fallback UI archive hash is recorded in `bitnet_ui_build_assets.json`. It is not a pinned inference dependency; the web UI is disabled. Omitting those assets in a fresh build changes the native binary hash, so it is not a byte-identical reconstruction. For exact reconstruction retain the recorded archive/build assets rather than fetching a moving `latest` URL.

No inference sources were patched. The web UI is disabled at runtime. Original complete CMake cache is archived as `bitnet_cmake_cache.txt`; build/configure logs are under `logs/bitnet_*`.

## Model/tokenizer provisioning

Download these **pinned** URLs, not `main`:

- Model to `models/BitNet-b1.58-2B-4T-I2_S.gguf`: `https://huggingface.co/microsoft/BitNet-b1.58-2B-4T-gguf/resolve/a1f2f1c765812aa8af3f6eda4a313707064bba15/ggml-model-i2_s.gguf`
- Tokenizer to `vendor/bitnet-tokenizer.json`: `https://huggingface.co/microsoft/BitNet-b1.58-2B-4T/resolve/04c3b9ad9361b824064a1f25ea60a8be9599b127/tokenizer.json`

Verify model SHA256 `4221b252fdd5fd25e15847adfeb5ee88886506ba50b8a34548374492884c2162` and tokenizer checksum in the benchmark manifest. Archived `results/bitnet_tokenizer_config.json` and `prompts/bitnet_chat_template.jinja` come from that same official tokenizer revision.

The harness explicitly supplies this official chat template, overrides missing pre-tokenizer metadata to `llama-bpe` and stale EOS to 128009, then verifies actual prompt rendering and token IDs against the official tokenizer before any completion. These corrections do not change weight bytes. See `bitnet_protocol.md` for the failed setup preflights and decoding-only URL regex omission.

## Run

```sh
python3 -m venv .venv-bitnet
.venv-bitnet/bin/pip install -r requirements-bitnet.lock
.venv-bitnet/bin/pytest -q
.venv-bitnet/bin/python benchmark_bitnet.py --smoke --output results/bitnet_smoke_rerun.jsonl
.venv-bitnet/bin/python benchmark_bitnet.py --output results/bitnet_development_rerun.jsonl
```

The harness owns one server on localhost:8084, proves slot idleness before requests, and shuts down that process afterward. Use `--port` if that port is already occupied. Fresh output paths are required; failures are never silently retried. Native timeout/server errors stop the run and remain recorded. Rebuilding may change native hashes, so compare against the saved manifest rather than relying only on source revision names.
