import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))

from build_python_launcher import render_launcher


class PythonLauncherTests(unittest.TestCase):
    def test_embedded_executable_round_trips(self):
        executable = b"MZ" + bytes(range(256)) * 20
        source = render_launcher(executable)
        compile(source, "pelton.py", "exec")
        namespace = {}
        exec(source, namespace)
        self.assertEqual(namespace["_embedded_backend"](), executable)
        self.assertIn("npm --loglevel verbose start", source)
        self.assertIn("on port {_PORT}", source)
        self.assertIn('os.environ.get("LOCALAPPDATA"', source)
        self.assertIn('f\'"{executable}" web\'', source)

    def test_rejects_non_windows_executable(self):
        with self.assertRaisesRegex(ValueError, "Windows executable"):
            render_launcher(b"not an executable")


if __name__ == "__main__":
    unittest.main()
