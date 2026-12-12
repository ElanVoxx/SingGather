"""Local Linux dashboard samples. Never sent to or collected from remote Agents."""

import os
import platform
import shutil
import threading
import time
from collections import deque
from functools import cache
from pathlib import Path

_history = deque(maxlen=60)
_last = None
_lock = threading.Lock()


@cache
def cpu_model():
    try:
        with Path("/proc/cpuinfo").open(errors="replace") as f:
            for line in f:
                if line.startswith("model name"):
                    return line.partition(":")[2].strip()
    except OSError:
        pass
    return platform.processor() or platform.machine()


def sample():
    global _last
    with _lock:
        now = time.monotonic()
        if _last and now - _last[0] < 2:
            return _history[-1]
        disk = shutil.disk_usage("data")
        result = dict(
            cpu=None,
            ram=None,
            rx=None,
            tx=None,
            cores=os.cpu_count(),
            system=platform.system() + " " + platform.release(),
            arch=platform.machine(),
            disk=disk.total,
            used=disk.used,
            uptime=None,
            model=cpu_model(),
            load=None,
        )
        try:
            fields = {
                k: int(v.split()[0]) * 1024
                for k, v in (
                    row.split(":", 1)
                    for row in Path("/proc/meminfo").read_text().splitlines()
                )
            }
            result.update(
                ram=fields["MemTotal"],
                memory=fields["MemTotal"] - fields["MemAvailable"],
                swap=fields["SwapTotal"],
                swap_used=fields["SwapTotal"] - fields["SwapFree"],
            )
            result["uptime"] = int(float(Path("/proc/uptime").read_text().split()[0]))
            result["load"] = Path("/proc/loadavg").read_text().split()[:3]
            stat = list(
                map(int, Path("/proc/stat").read_text().splitlines()[0].split()[1:9])
            )
            total, idle = sum(stat), sum(stat[3:5])
            rx = tx = 0
            for row in Path("/proc/net/dev").read_text().splitlines()[2:]:
                iface, vals = row.split(":", 1)
                if iface.strip().startswith(("lo", "docker", "veth", "br-")):
                    continue
                data = vals.split()
                rx += int(data[0])
                tx += int(data[8])
            if _last:
                stamp, t, i, r, x = _last
                if total > t:
                    result["cpu"] = round(
                        max(0, min(100, 100 * (1 - (idle - i) / (total - t)))), 1
                    )
                result.update(
                    rx=max(0, int((rx - r) / (now - stamp))),
                    tx=max(0, int((tx - x) / (now - stamp))),
                )
            _last = now, total, idle, rx, tx
        except (OSError, KeyError, IndexError, ValueError):
            pass
        _history.append(result)
        return result


def snapshot():
    current = sample()
    with _lock:
        return dict(
            current,
            history=[[s["rx"], s["tx"]] for s in _history if s["rx"] is not None],
        )
