# 临时本地 OSS

OSS 提供原生 gRPC 上传 API，通过 xrpc/etcd 注册发现；独立 Gin HTTP 端口公开读取本地资源。不使用 MySQL 或 Redis，不自动更新消息、用户头像资料，不裁剪图片、不生成缩略图。未来替换存储时保留 RPC 与 HTTP 上传入口，调整 storage 和资源 URL 的实现。

## 运行

从仓库根目录运行，先启动 etcd 和 OSS，再启动 interfaces：

```sh
go run ./apps/oss/cmd -cfg configs/oss.yaml
go run ./apps/interfaces/cmd -cfg configs/interfaces.yaml
```

默认 gRPC 为 `127.0.0.1:6806`，公开 HTTP 为 `0.0.0.0:8083`。`storage_dir` 默认 `.tmp/oss`，相对路径以启动工作目录为准；目录自动创建。`public_base_url` 必须改为客户端能访问的域名或 IP，例如 `http://192.168.1.10:8083`。这是 HTTP 服务根地址，不包含 `/files`；如经过反向代理可包含代理路径前缀。监听 IP/端口与公开地址分别配置。内部服务的 namespace、服务名、service_secret 应与网关匹配，网关配置 `grpc.oss.service_name: oss`。

本地文件只位于当前 OSS 实例磁盘；临时方案应部署单实例并保留存储目录。重启进程保留文件，清空目录后原资源失效。不提供自动过期、删除、去重及分布式存储。

## API 与调用方式

上传在 interfaces 的 JWT 保护分组注册，每次 `multipart/form-data` 传一个 `file` 字段：

| 方法 | 网关路径 | OSS RPC | 上限 |
| --- | --- | --- | --- |
| POST | `/api/oss/upload_file` | `UploadFile` | 20 MiB |
| POST | `/api/oss/upload_image` | `UploadImage` | 10 MiB |
| POST | `/api/oss/upload_avatar` | `UploadAvatar` | 5 MiB |
| GET | `/api/oss/resolve?resource_id=...` | `Resolve` | 返回存在资源的 URL |

所有 RPC 通过 `xrpc.ServiceAuth` 验证内部凭证。可信 UID 由网关注入 Req；HTTP 输入不能覆盖。当前一元 RPC 传输文件 bytes，接收上限为 20 MiB 加 64 KiB 协议开销；不适合大文件或高并发上传。网关限制总请求体和文件大小，表单临时文件在调用前清理。

```sh
curl -H "Authorization: Bearer $ACCESS_TOKEN" \
  -F 'file=@/path/to/image.png' \
  http://127.0.0.1:8080/api/oss/upload_image
```

成功沿用 `code/msg/data`，data 包含 `resource_id`、`url`、原始 `file_name`、`size_bytes`、`mime_type`，图片另含 `width/height`。存储名为 UUID v4 加扩展名，不使用原始路径。普通文件仅保留安全的字母数字扩展名；图片根据内容识别扩展名，支持 JPEG、PNG、GIF，先检查图片头和尺寸（单边不超过 32768，最多 1 亿像素），再完整解码校验内容；GIF 校验全部帧，损坏或不完整的图片不发布资源。保存原始字节，不转码。

聊天消息沿用 `pb_msg.ResourceRef`：将 `resource_id/size_bytes/mime_type` 写入 source.object 或 source；`expires_ts=0`，Chatly 通过启动配置 resource_url 和 resource_id 拼接访问地址。图片尺寸写入 `ImageAsset.width/height`，未生成缩略图时使用 source。头像上传后，把 resource_id 写入 `/api/user/update` 的 `avatar_small/avatar_medium/avatar_large`；临时方案可将同一个资源 ID 用于三种尺寸。

## 公开访问

OSS 的 Gin 注册 `GET/HEAD /files/:resource_id`，无需额外配置 StaticFS。通过严格文件名规则读取单个文件，不暴露目录列表或上传临时文件。使用 ServeContent 支持 Range、HEAD、条件请求；图片可直接展示，其他内容作为附件下载，并设置 nosniff。只有完整写入后的文件才公开，失败/取消会清理临时文件。

知道 URL 的任何人均可访问资源，与聊天会话权限无关。这是本次临时方案的明确行为。

## 目录与验证

- `cmd`：入口；`di`：依赖图。
- `internal/config`：配置；`internal/server`：gRPC/HTTP 生命周期。
- `internal/service`：上传业务；`internal/storage`：本地文件读写。
- `client`：供网关注入的 gRPC 客户端。

```sh
sh scripts/proto/oss.sh
env -u GOROOT go test ./apps/oss/... ./apps/interfaces/...
git diff --check
```

server 测试通过真实内存 gRPC 链路验证内部凭证、超过默认 RPC 大小的上传、图片类型/尺寸、公开读取、HEAD/Range、资源解析和临时文件清理；网关测试覆盖可信 UID、multipart 绑定与路由鉴权。不依赖外部 etcd 或现有业务数据。
