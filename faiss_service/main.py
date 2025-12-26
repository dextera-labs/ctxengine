"""
FAISS-GPU Vector Search Service

Exposes FAISS operations over HTTP. GPU-accelerated, no fallbacks.
"""

import os
import time
from contextlib import asynccontextmanager
from typing import Annotated

import faiss
import numpy as np
import tomli
from fastapi import FastAPI, HTTPException, Query
from pydantic import BaseModel, Field

# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------

def load_config() -> dict:
    config_path = os.environ.get("VSEARCH_CONFIG", "/etc/vsearch/vsearch.toml")
    with open(config_path, "rb") as f:
        return tomli.load(f)


CONFIG = load_config()
INDEX_CFG = CONFIG["index"]
DIMENSION = INDEX_CFG["dimension"]
METRIC = faiss.METRIC_L2 if INDEX_CFG["metric"] == "L2" else faiss.METRIC_INNER_PRODUCT
GPU_DEVICE = INDEX_CFG["gpu_device"]

# ---------------------------------------------------------------------------
# Index Management
# ---------------------------------------------------------------------------

class IndexManager:
    """Manages FAISS-GPU index lifecycle."""

    def __init__(self):
        self._index: faiss.Index | None = None
        self._gpu_res: faiss.StandardGpuResources | None = None
        self._id_map: dict[int, str] = {}  # internal_id -> external_id
        self._next_id: int = 0

    def initialize(self) -> None:
        """Initialize GPU resources and create index."""
        self._gpu_res = faiss.StandardGpuResources()
        
        # Create IVF index on CPU first, then transfer to GPU
        nlist = INDEX_CFG["nlist"]
        quantizer = faiss.IndexFlatL2(DIMENSION) if METRIC == faiss.METRIC_L2 else faiss.IndexFlatIP(DIMENSION)
        cpu_index = faiss.IndexIVFFlat(quantizer, DIMENSION, nlist, METRIC)
        
        # Transfer to GPU
        self._index = faiss.index_cpu_to_gpu(self._gpu_res, GPU_DEVICE, cpu_index)

    def train(self, vectors: np.ndarray) -> None:
        """Train the index with representative vectors."""
        if self._index is None:
            raise RuntimeError("Index not initialized")
        if not self._index.is_trained:
            self._index.train(vectors)

    def add(self, vectors: np.ndarray, ids: list[str]) -> list[int]:
        """Add vectors with external IDs. Returns internal IDs."""
        if self._index is None:
            raise RuntimeError("Index not initialized")
        if not self._index.is_trained:
            raise RuntimeError("Index not trained")
        
        n = vectors.shape[0]
        internal_ids = list(range(self._next_id, self._next_id + n))
        self._next_id += n
        
        for internal_id, external_id in zip(internal_ids, ids):
            self._id_map[internal_id] = external_id
        
        self._index.add(vectors)
        return internal_ids

    def search(self, vectors: np.ndarray, k: int) -> tuple[np.ndarray, list[list[str]]]:
        """Search for k nearest neighbors. Returns distances and external IDs."""
        if self._index is None:
            raise RuntimeError("Index not initialized")
        
        # Set nprobe for search quality
        self._index.nprobe = INDEX_CFG["nprobe"]
        
        distances, indices = self._index.search(vectors, k)
        
        # Map internal IDs to external IDs
        external_ids = []
        for row in indices:
            row_ids = []
            for idx in row:
                if idx >= 0 and idx in self._id_map:
                    row_ids.append(self._id_map[idx])
                else:
                    row_ids.append("")
            external_ids.append(row_ids)
        
        return distances, external_ids

    def count(self) -> int:
        """Return number of vectors in index."""
        if self._index is None:
            return 0
        return self._index.ntotal

    def is_trained(self) -> bool:
        """Return whether index is trained."""
        if self._index is None:
            return False
        return self._index.is_trained


INDEX = IndexManager()

# ---------------------------------------------------------------------------
# Request/Response Models
# ---------------------------------------------------------------------------

class TrainRequest(BaseModel):
    vectors: list[list[float]] = Field(..., description="Training vectors")


class AddRequest(BaseModel):
    vectors: list[list[float]] = Field(..., description="Vectors to add")
    ids: list[str] = Field(..., description="External IDs for vectors")


class AddResponse(BaseModel):
    count: int


class SearchRequest(BaseModel):
    vectors: list[list[float]] = Field(..., description="Query vectors")
    k: int = Field(default=10, ge=1, le=1000, description="Number of neighbors")


class SearchResult(BaseModel):
    id: str
    distance: float


class SearchResponse(BaseModel):
    results: list[list[SearchResult]]
    latency_ms: float


class HealthResponse(BaseModel):
    status: str
    index_size: int
    is_trained: bool
    dimension: int


# ---------------------------------------------------------------------------
# Application
# ---------------------------------------------------------------------------

@asynccontextmanager
async def lifespan(app: FastAPI):
    INDEX.initialize()
    yield


app = FastAPI(
    title="vsearch-faiss",
    description="FAISS-GPU Vector Search Service",
    version="1.0.0",
    lifespan=lifespan,
)


@app.get("/health", response_model=HealthResponse)
def health():
    """Health check endpoint."""
    return HealthResponse(
        status="ok",
        index_size=INDEX.count(),
        is_trained=INDEX.is_trained(),
        dimension=DIMENSION,
    )


@app.post("/train")
def train(req: TrainRequest):
    """Train the index with representative vectors."""
    vectors = np.array(req.vectors, dtype=np.float32)
    if vectors.shape[1] != DIMENSION:
        raise HTTPException(
            status_code=400,
            detail=f"Vector dimension mismatch: got {vectors.shape[1]}, expected {DIMENSION}",
        )
    INDEX.train(vectors)
    return {"status": "trained", "vectors_used": vectors.shape[0]}


@app.post("/add", response_model=AddResponse)
def add(req: AddRequest):
    """Add vectors to the index."""
    if len(req.vectors) != len(req.ids):
        raise HTTPException(
            status_code=400,
            detail=f"Vector count ({len(req.vectors)}) != ID count ({len(req.ids)})",
        )
    
    vectors = np.array(req.vectors, dtype=np.float32)
    if vectors.shape[1] != DIMENSION:
        raise HTTPException(
            status_code=400,
            detail=f"Vector dimension mismatch: got {vectors.shape[1]}, expected {DIMENSION}",
        )
    
    INDEX.add(vectors, req.ids)
    return AddResponse(count=INDEX.count())


@app.post("/search", response_model=SearchResponse)
def search(req: SearchRequest):
    """Search for nearest neighbors."""
    start = time.perf_counter()
    
    vectors = np.array(req.vectors, dtype=np.float32)
    if vectors.shape[1] != DIMENSION:
        raise HTTPException(
            status_code=400,
            detail=f"Vector dimension mismatch: got {vectors.shape[1]}, expected {DIMENSION}",
        )
    
    distances, ids = INDEX.search(vectors, req.k)
    
    results = []
    for dist_row, id_row in zip(distances, ids):
        row_results = [
            SearchResult(id=id_, distance=float(dist))
            for dist, id_ in zip(dist_row, id_row)
            if id_  # Skip empty IDs
        ]
        results.append(row_results)
    
    latency_ms = (time.perf_counter() - start) * 1000
    return SearchResponse(results=results, latency_ms=latency_ms)
