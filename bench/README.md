# 可复现对照压测套件 (`bench/`)

本目录用于在**同机同等 Docker 容器资源配额**（`2.0 vCPU` / `512 MiB RAM`）下，对比 **Go-AI-MCP-Gateway** 与等价异步 Python **FastAPI** 对照网关的数据面性能、内存占用及长连接可靠性。

## 目录结构

- `mock-upstream/`：纯标准库 Go 确定性双协议 Mock 上游（支持 `/v1/chat/completions` 与 `/v1/responses`，默认注入固定 `500ms` TTFT、`20ms` chunk 间隔与 `20` chunks）。
- `baseline-fastapi/`：等价异步 FastAPI 对照实现（PostgreSQL 内存快照 + SHA-256 校验、完全一致的 Redis Lua `Reserve`/`Commit`、`httpx.AsyncClient` SSE 流式转发及 `asyncio.Queue` 批量写账本，`uvicorn --workers 2`）。
- `runner/`：纯标准库 Go 负载发压与泄漏/租约核验器，自动完成夹具预置、阶梯并发压测、断连协程归零与过期租约回收校验。
- `scripts/run_bench.sh`：一键拉起 [docker-compose.bench.yml](../deploy/docker-compose.bench.yml) 并产出 JSON / Markdown 对比报告至 `bench/results/`。

## 一键运行

```bash
# 全量阶梯并发 (200 / 500 / 1000) + 双协议对比 + 200 路断连与租约回收核验
make bench

# 自定义并发阶梯（例如快速冒烟）
BENCH_CONCURRENCY="50,100" BENCH_DISCONNECT_COUNT=50 make bench
```

报告输出路径：`bench/results/latest-report.md`（以及带时间戳的 `.json` / `.md` 文件）。
