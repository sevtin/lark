# 协议生成

在仓库根目录执行对应模块的脚本。msg.sh 只为本次 protoc 输入添加字段标签，再分别调用 conversation.sh、social.sh 和 event.sh。会话消息与缓存协议由 conversation.sh 一起重新生成。连续执行两次后检查生成文件一致性，避免重复写入 form 标签。
