# Benchmark Suite (`bench/`)

在同机同等 Docker 容器配额（`2.0 vCPU` / `512 MiB`）下对比 `Go-AI-Gateway` 与异步 Python FastAPI 基线网关。

```bash
make bench
make bench-down
```

报告输出至 `bench/results/latest-report.md`（已加入 `.gitignore`）。
