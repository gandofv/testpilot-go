#!/bin/bash
set -eu
cd "$(dirname "$0")"
if [[ "$(uname -s)" != Darwin || "$(uname -m)" != arm64 ]]; then
  echo "此运行包适用于 Apple Silicon Mac。其他平台请从源码运行。"
  exit 1
fi
if [[ ! -x ./testpilot ]]; then
  echo "请将本脚本与编译好的 testpilot 放在同一目录。"
  exit 1
fi
if [[ ! -f "${STATE_FILE:-./data/state.json}" && -z "${ADMIN_PASSWORD:-}" ]]; then
  read -r -s -p '首次启动，请设置 admin 密码（至少 8 位）并按回车：' ADMIN_PASSWORD
  echo
  export ADMIN_PASSWORD
fi
if [[ -z "${AI_CHAT_URL:-}" && -z "${GROQ_API_KEY:-}" ]]; then
  echo '可选 Groq · GPT-OSS 120B。仅使用免费额度时请先确认账号为 Free Plan。'
  echo '创建密钥 https://console.groq.com/keys 。密钥仅在本次运行有效。'
  read -r -s -p '粘贴 Groq API Key 后按回车（输入隐藏，直接回车跳过）：' GROQ_API_KEY
  echo
  export GROQ_API_KEY
fi
echo "请打开 http://127.0.0.1:8080 ，账号 admin。停止服务请按 Control + C。"
exec ./testpilot
