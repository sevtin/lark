#!/usr/bin/env python3
"""End-to-end API contract test against isolated MySQL and namespaced Redis/etcd.

Prerequisite: scripts/mysql/docker-compose.user-test.yaml with schema_user.sql, schema_wallet.sql and schema_friend.sql
loaded into its throwaway MySQL. Redis defaults to 6379, etcd to 2379.
This script starts real user and interfaces binaries and shuts both down.
"""
import concurrent.futures
import json
import hashlib
import re
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[2]
VERIFICATION_CODE = re.search(r"development_code: ['\"]?([0-9]{6})", (ROOT / 'configs/user.yaml').read_text())[1]


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def run():
    namespace = "swallow-test-" + uuid.uuid4().hex
    user_port, http_port = free_port(), free_port()
    env = os.environ.copy()
    env.pop("GOROOT", None)  # Avoid a shell GOROOT pointing at another toolchain.
    processes = []
    with tempfile.TemporaryDirectory(prefix="swallow-user-") as directory:
        tmp = Path(directory)
        for name in ("user", "interfaces"):
            subprocess.run(["go", "build", "-o", str(tmp / name), f"./apps/{name}/cmd"],
                           cwd=ROOT, env=env, check=True)
        user_cfg = (ROOT / "configs/user.yaml").read_text()
        user_cfg = user_cfg.replace("port: 6800", f"port: {user_port}")
        user_cfg = user_cfg.replace("127.0.0.1:3306", os.getenv("USER_TEST_MYSQL", "127.0.0.1:23306"))
        user_cfg = user_cfg.replace("username: swallow", "username: root")
        user_cfg = user_cfg.replace("password: swallow", "password: swallow-test")
        user_cfg = user_cfg.replace("/swallow/services", f"/{namespace}")
        user_cfg = user_cfg.replace('prefix: "sw:"', f"prefix: '{namespace}:'")
        user_cfg = user_cfg.replace("instance_id: user-1", f"instance_id: {namespace}")
        gateway_cfg = (ROOT / "configs/interfaces.yaml").read_text()
        gateway_cfg = gateway_cfg.replace("port: 8080", f"port: {http_port}")
        gateway_cfg = gateway_cfg.replace("/swallow/services", f"/{namespace}")
        gateway_cfg = gateway_cfg.replace('prefix: "sw:"', f"prefix: '{namespace}:'")
        (tmp / "user.yaml").write_text(user_cfg)
        (tmp / "interfaces.yaml").write_text(gateway_cfg)
        base = f"http://127.0.0.1:{http_port}"
        log = (tmp / "services.log").open("w+")
        try:
            for name in ("user", "interfaces"):
                processes.append(subprocess.Popen([str(tmp / name), "-cfg", str(tmp / (name + ".yaml"))],
                                                  cwd=ROOT, stdout=log, stderr=log, env=env))

            def request(path, data=None, token=None, expected=0, method=None):
                if method is None:
                    method = "GET" if path in ("/api/user/detail", "/api/user/search", "/api/user/config", "/api/user/device_list") else "POST"
                headers = {"Content-Type": "application/json"}
                if token:
                    headers["Authorization"] = "Bearer " + token
                # Test inputs use raw passwords; the HTTP contract sends one MD5 digest.
                if data:
                    data = {key: hashlib.md5(value.encode()).hexdigest() if key in ('password', 'old_password') and len(value.encode()) >= 8 else value for key, value in data.items()}
                body = json.dumps(data or {}).encode()
                if method == "GET":
                    path += "?" + urllib.parse.urlencode(data or {})
                    body = None
                req = urllib.request.Request(base + path, data=body, headers=headers, method=method)
                with urllib.request.urlopen(req, timeout=10) as response:
                    result = json.load(response)
                assert result["code"] == expected, (path, result, expected)
                return result.get("data", {})

            deadline = time.monotonic() + 30
            while True:
                if any(proc.poll() is not None for proc in processes):
                    raise AssertionError("a service exited during startup")
                try:
                    request("/open/user/sign_in", {
                        "account_id": "readiness", "password": "incorrect", "device_id": "ready", "platform": 1,
                    }, expected=401)
                    break
                except (OSError, AssertionError, urllib.error.URLError):
                    if time.monotonic() > deadline:
                        raise
                    time.sleep(0.2)

            suffix = str(time.time_ns())[-12:]
            phone_a, phone_b, phone_c = "18" + suffix, "19" + suffix, "17" + suffix
            password = "Password-123"
            account_id = "user_" + uuid.uuid4().hex[:12]

            def code(phone, purpose):
                return request("/open/user/send_code", {
                    "country_code": "+86", "phone": phone, "purpose": purpose,
                })

            def signup(phone, nickname):
                assert code(phone, "sign_up")["retry_after"] == 60
                return request("/open/user/sign_up", {
                    "country_code": "+86", "phone": phone, "code": VERIFICATION_CODE, "password": password,
                    "device_id": "device-1", "platform": 1, "nickname": nickname,
                })

            def login(phone, device="device-1", pwd=password, identifier=None):
                identity = {"account_id": identifier} if identifier else {"country_code": "+86", "phone": phone}
                return request("/open/user/sign_in", dict(identity, password=pwd, device_id=device, platform=1))

            a, b = signup(phone_a, "Alice"), signup(phone_b, "Bob")
            # UID is a MySQL auto-increment value; session IDs remain snowflakes.
            assert isinstance(a["uid"], str) and a["uid"].isdecimal() and int(a["uid"]) > 0
            assert isinstance(a["session_id"], str) and int(a["session_id"]) > 2**53
            ta, tb = a["access_token"], b["access_token"]
            # Caller IDs are injected by the gateway and cannot be overridden by JSON.
            request("/api/user/update_config", {"uid": a["uid"], "notify_preview": False}, tb)
            assert request("/api/user/config", token=ta)["notify_preview"] is True
            assert request("/api/user/config", token=tb)["notify_preview"] is False
            request("/api/user/detail", expected=401)
            request("/api/user/detail", token=ta + "tampered", expected=401)
            assert request("/api/user/detail", token=ta, method="GET")["uid"] == a["uid"]
            # Body credentials never override the Authorization header.
            request("/api/user/detail", {"access_token": ta}, expected=401)
            request("/open/user/sign_in", {"password": "short"}, expected=1702)
            request("/api/user/update", {"gender": 3}, ta, expected=1702)
            request("/api/user/update", {"timezone": "Unknown/Zone"}, ta, expected=1702)
            request("/api/user/update", {"account_id": account_id, "nickname": "Alice Updated", "birth_date": "2000-01-01"}, ta)
            request("/api/user/update", {"account_id": account_id, "nickname": "must roll back"}, tb, expected=1409)
            assert request("/api/user/detail", token=tb)["nickname"] == "Bob"
            request("/api/user/detail", {"target_uid": a["uid"]}, tb, expected=1403)
            detail = request("/api/user/search", {"account_id": account_id}, tb)
            assert detail["account_id"] == account_id and detail["birth_date"] == "2000-01-01"
            assert set(detail) == {"uid", "account_id", "nickname", "bio", "gender", "birth_date", "city_id", "avatar_small", "is_friend", "blocked", "blocked_by"}
            assert not detail["is_friend"] and not detail["blocked"] and not detail["blocked_by"]
            request("/api/user/update", {"bio": "temporary", "gender": 1, "city_id": 10}, ta)
            request("/api/user/update", {"nickname": None, "bio": "", "gender": 0, "city_id": 0, "birth_date": ""}, ta)
            partial = request("/api/user/detail", token=ta)
            assert partial["nickname"] == "Alice Updated" and partial["bio"] == ""
            assert partial["gender"] == 0 and partial["city_id"] == 0 and partial["birth_date"] == ""
            assert request("/api/user/search", {"account_id": account_id}, tb, method="GET")["uid"] == a["uid"]
            assert request("/api/user/search", {"country_code": "+86", "phone": phone_a}, tb)["uid"] == a["uid"]
            request("/api/user/search", {"phone": phone_a}, tb, expected=1702)
            request("/api/user/update_config", {
                "friend_policy": 0, "allow_phone_search": False, "allow_account_id_search": False,
                "notify_enabled": False, "notify_preview": False,
            }, ta)
            cfg = request("/api/user/config", token=ta, method="GET")
            assert cfg == {"friend_policy": 0, "allow_phone_search": False, "allow_account_id_search": False,
                           "notify_enabled": False, "notify_preview": False}, cfg
            request("/api/user/update_config", {"notify_enabled": None}, ta)
            assert request("/api/user/config", token=ta)["notify_enabled"] is False
            request("/api/user/search", {"account_id": account_id}, tb, expected=1404)
            request("/api/user/search", {"country_code": "+86", "phone": phone_a}, tb, expected=1404)
            request("/api/user/update_config", {"allow_phone_search": True, "allow_account_id_search": True}, ta)

            # Concurrent use of the same refresh token must commit exactly once.
            def refresh(_):
                try:
                    return request("/open/user/refresh_token", {"refresh_token": a["refresh_token"]})
                except AssertionError as exc:
                    assert exc.args[0][1]["code"] == 401, exc
                    return None

            with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
                results = [item for item in pool.map(refresh, range(6)) if item]
            assert len(results) == 1, results
            a = results[0]
            request("/api/user/issue_ws_token", token=ta, expected=401)
            request("/api/user/config", token=ta)
            ta = a["access_token"]
            second = login(phone_a, "device-2", identifier=account_id)
            third = login(phone_a, "device-3")
            devices = request("/api/user/device_list", token=ta, method="GET")["devices"]
            assert len(devices) == 3 and sum(device["current"] for device in devices) == 1
            assert all(device["login_ts"] > 0 and device["login_ip"] == "127.0.0.1" for device in devices)
            assert {device["device_id"] for device in devices} == {"device-1", "device-2", "device-3"}
            request("/api/user/remove_device", {"session_id": b["session_id"]}, ta, expected=1404)
            request("/api/user/remove_device", {"session_id": second["session_id"]}, ta)
            request("/api/user/issue_ws_token", token=second["access_token"], expected=401)
            request("/open/user/refresh_token", {"refresh_token": second["refresh_token"]}, expected=401)
            restored = login(phone_a, "device-2")
            assert restored["session_id"] == second["session_id"]
            request("/api/user/update_password", {"old_password": password, "password": "New-Password-123"}, ta)
            for token in (ta, third["access_token"], restored["access_token"]):
                request("/api/user/issue_ws_token", token=token, expected=401)
            code(phone_a, "reset_password")
            request("/open/user/reset_password", {
                "country_code": "+86", "phone": phone_a, "code": VERIFICATION_CODE, "password": "Reset-Password-123",
            })
            a = login(phone_a, pwd="Reset-Password-123")
            request("/api/user/sign_out", token=a["access_token"])
            request("/api/user/issue_ws_token", token=a["access_token"], expected=401)
            request("/api/user/config", token=a["access_token"])
            request("/open/user/refresh_token", {"refresh_token": a["refresh_token"]}, expected=401)
            a = login(phone_a, pwd="Reset-Password-123")
            request("/api/user/delete", {"password": "wrong-password"}, a["access_token"], expected=401)
            request("/api/user/delete", {"password": "Reset-Password-123"}, a["access_token"])
            request("/api/user/issue_ws_token", token=a["access_token"], expected=401)
            request("/api/user/search", {"account_id": account_id}, tb, expected=1404)
            # Deleting an account releases its account_id but keeps the phone reserved.
            request("/api/user/update", {"account_id": account_id}, tb)

            code(phone_c, "sign_up")
            request("/open/user/send_code", {"country_code": "+86", "phone": phone_c, "purpose": "sign_up"}, expected=1429)
            for _ in range(5):
                request("/open/user/sign_up", {
                    "country_code": "+86", "phone": phone_c, "code": "000000", "password": password,
                    "device_id": "attempts", "platform": 1,
                }, expected=1702)
            request("/open/user/sign_up", {
                "country_code": "+86", "phone": phone_c, "code": VERIFICATION_CODE, "password": password,
                "device_id": "attempts", "platform": 1,
            }, expected=1702)
            # Verify a consumed code cannot be replayed.
            request("/open/user/reset_password", {
                "country_code": "+86", "phone": phone_a, "code": VERIFICATION_CODE, "password": password,
            }, expected=1702)
            print("PASS: 15 APIs, validation, account_id privacy/uniqueness, refresh CAS, device ownership/recovery, revocation, verification throttling/replay")
        except BaseException:
            log.flush()
            log.seek(0)
            print(log.read()[-12000:])
            raise
        finally:
            for proc in reversed(processes):
                if proc.poll() is None:
                    proc.send_signal(signal.SIGTERM)
            for proc in processes:
                try:
                    proc.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
            log.close()


if __name__ == "__main__":
    run()
