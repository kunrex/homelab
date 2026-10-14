"""Stop only tracked experiment servers, with PID identity checks."""
from pathlib import Path
import psutil
ROOT=Path(__file__).resolve().parent
for name,marker in [('application','server:app'),('inference','llama-server')]:
    path=ROOT/f'logs/{name}.pid'
    if not path.exists(): continue
    pid=int(path.read_text())
    try:
        proc=psutil.Process(pid)
        if Path(proc.cwd()).resolve()!=ROOT or not any(marker in arg for arg in proc.cmdline()):
            raise RuntimeError(f'Refusing to stop PID {pid}: identity does not match')
        proc.terminate()
        proc.wait(timeout=30)
        print(f'Stopped {name} PID {pid}')
    except psutil.NoSuchProcess: print(f'{name} PID {pid} already stopped')
