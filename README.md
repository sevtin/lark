# LARK

LARK 是面向大规模社交关系与群聊的即时通讯系统，包含 Go 服务端和基于 Vue 3 的 Chatly Web 客户端。HTTP 承载业务命令与查询，WebSocket 承载在线下行。

## 核心能力

- **十万级好友关系**：游标分页与增量同步支撑大规模关系、会话列表；客户端保存同步进度。
- **群聊**：支持 30 人群聊；普通群消息共享写入，不按成员数复制消息或逐人更新会话。
- **批量转发**：压缩目标列表、异步处理，单任务最多 10 万个目标会话。
- **可靠消息链路**：Kafka 解耦处理，消息与 outbox 同事务写入，幂等回执区分受理和落库。
- **断线恢复**：消息序号与变化水位驱动增量同步，重连后校准跨端状态。

## 架构设计

![LARK 系统架构图](images/architecture.png)

会话域与消息域分别维护变化索引，通过有界分页和内部 RPC 组合读模型。

主要代码位于 `apps/`（服务端应用）、`domain/`（数据访问）、`pkg/`（公共组件与协议）、`chatly/`（Web 客户端）和 `configs/`（应用配置）。协议与接口说明见[接口文档](apps/interfaces/readme.md)，客户端说明见 [Chatly Web](chatly/readme.md)。

## 界面预览

![Chatly Web 聊天界面](images/chatly-preview.png)

## 项目启动方式

本机运行需要 Docker、Python 3 和 Go 1.26.5；启动 Chatly Web 还需要 Node.js 22.12+ 和 npm。先按[运行环境说明](scripts/dev/readme.md)准备 Redis、etcd 和 Kafka 容器；初始化脚本会启动 MySQL 并构建服务。

在仓库根目录执行：

```sh
sh scripts/dev/init.sh
```

```sh
python3 scripts/dev/services.py start
python3 scripts/dev/services.py status
curl -f http://127.0.0.1:8080/healthz
```

HTTP API 监听 `127.0.0.1:8080`，WebSocket 网关监听 `127.0.0.1:8082/ws`，文件服务监听 `127.0.0.1:8083`。配置位于 `configs/*.yaml`。修改代码后运行 `python3 scripts/dev/services.py build` 重新构建。

启动 Chatly Web：

```sh
cd chatly
npm ci
npm run dev
```

浏览器访问 `http://127.0.0.1:5173`。退出客户端目录后停止服务端：

```sh
cd ..
python3 scripts/dev/services.py stop
```

更多启停、日志与验证命令见[运行环境说明](scripts/dev/readme.md)。
