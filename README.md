# LARK

LARK 是面向大规模社交关系与群聊的即时通讯系统，包含 Go 服务端和 Vue 3 Web 客户端。HTTP 承载业务命令与查询，WebSocket 承载在线下行。

## 核心能力

- **10 万好友开发数据**：游标分页与增量同步支撑大规模关系、会话列表；IndexedDB 保存同步进度。
- **30 万人大群**：已支持单群最多 30 万成员；普通群消息共享写入，不按成员数复制消息或逐人更新会话。
- **批量转发**：压缩目标列表、异步处理，单任务最多 10 万个目标会话。
- **可靠消息链路**：Kafka 解耦处理，消息与 outbox 同事务写入，幂等回执区分受理和落库。
- **断线恢复**：消息序号与变化水位驱动增量同步，重连后校准跨端状态。

## 架构设计

![LARK 系统架构图](images/architecture.png)

会话域与消息域分别维护变化索引，通过有界分页和内部 RPC 组合读模型。

**规模边界**：新建群默认上限 **30 万人**，已有群可由群主将人数上限调整至 30 万。10 万好友与 10 万转发目标分别是开发数据规模和接口上限。

主要代码位于 `apps/`（服务端应用）、`domain/`（数据访问）、`pkg/`（公共组件与协议）、`chatly/`（Web 客户端）和 `configs/`（应用配置）。协议与接口说明见[接口文档](apps/interfaces/readme.md)，Web 交互说明见 [Chatly Web](chatly/readme.md)。

## 客户端预览

![Chatly Web 聊天界面](images/chatly-preview.png)

## 项目启动方式

以下步骤适用于仓库现有的**本机开发环境**。需要 Docker、Python 3、Go 1.26.5；启动 Web 客户端还需要 Node.js 22.12+ 和 npm。初始化脚本依赖本机已有的 `chatly02-redis-1`、`chatly02-etcd-1`、`chatly02-kafka-1` 容器；MySQL 由本仓库的 Compose 配置单独启动。请先启动 Docker，并确认这些依赖容器存在。依赖地址及配置要求见[本机开发环境](scripts/dev/readme.md)。

在仓库根目录初始化依赖、下载 Go 模块并构建服务端应用：

```sh
sh scripts/dev/init.sh
```

启动服务并检查状态：

```sh
python3 scripts/dev/services.py start
python3 scripts/dev/services.py status
curl -f http://127.0.0.1:8080/healthz
```

HTTP API 默认监听 `127.0.0.1:8080`，WebSocket 网关监听 `127.0.0.1:8082/ws`，OSS 公开文件服务监听 `127.0.0.1:8083`。服务配置位于 `configs/*.yaml`。修改 Go 代码后，可运行 `python3 scripts/dev/services.py build` 重新构建，再停止并启动服务。

启动 Web 客户端：

```sh
cd chatly
npm ci
npm run dev
```

浏览器访问 `http://127.0.0.1:5173`。开发服务器会将 API 和 WebSocket 请求转发到本机服务端。首次启动的开发数据库会导入测试账号；账号及验证码说明见 [Chatly Web 启动文档](chatly/readme.md)。

返回仓库根目录后停止服务端应用：

```sh
cd ..
python3 scripts/dev/services.py stop
```

该命令保留 Docker 依赖和数据库数据。更多服务启停、日志与验证命令见[本机开发环境](scripts/dev/readme.md)。
