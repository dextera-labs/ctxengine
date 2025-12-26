# FAISS-GPU service with Ada/Hopper/Blackwell support

FROM vsearch-base:latest

# Install numpy first (required for FAISS Python build)
RUN uv pip install numpy

# Build FAISS v1.13.2 from source with GPU support
RUN git clone --depth 1 --branch v1.13.2 https://github.com/facebookresearch/faiss.git /tmp/faiss \
    && cd /tmp/faiss \
    && cmake -B build \
        -DFAISS_ENABLE_GPU=ON \
        -DFAISS_ENABLE_PYTHON=ON \
        -DCMAKE_CUDA_ARCHITECTURES="89;90;100" \
        -DPython_EXECUTABLE=/workspace/.venv/bin/python \
        -DPython_INCLUDE_DIR=/usr/include/python3.12 \
        -DPython_NumPy_INCLUDE_DIR=$(/workspace/.venv/bin/python -c "import numpy; print(numpy.get_include())") \
        -DBUILD_TESTING=OFF \
        -DBUILD_SHARED_LIBS=ON \
    && cmake --build build -j$(nproc) --target faiss \
    && cmake --build build -j$(nproc) --target swigfaiss \
    && cp /tmp/faiss/build/faiss/libfaiss.so /usr/local/lib/ \
    && ldconfig \
    && VIRTUAL_ENV=/workspace/.venv uv pip install /tmp/faiss/build/faiss/python \
    && rm -rf /tmp/faiss

WORKDIR /app

# Install service dependencies
COPY faiss_service/requirements.txt .
RUN VIRTUAL_ENV=/workspace/.venv PATH="/workspace/.venv/bin:$PATH" uv pip install -r requirements.txt

COPY faiss_service/ .
COPY config/vsearch.toml /etc/vsearch/vsearch.toml

ENV VSEARCH_CONFIG=/etc/vsearch/vsearch.toml
ENV LD_LIBRARY_PATH=/usr/local/lib:/workspace/.venv/lib/python3.12/site-packages/faiss:$LD_LIBRARY_PATH

EXPOSE 50051

CMD ["/workspace/.venv/bin/uvicorn", "main:app", "--host", "0.0.0.0", "--port", "50051"]
