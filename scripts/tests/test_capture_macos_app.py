import importlib.util
from pathlib import Path
import signal
import subprocess
import tempfile
import unittest
from unittest.mock import MagicMock, patch

spec = importlib.util.spec_from_file_location("capture_macos_app", Path(__file__).parents[1] / "capture-macos-app.py")
capture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(capture)


class CaptureTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.bundle = Path(self.directory.name) / "Jamkit.app"
        self.output = Path(self.directory.name) / "image.png"
        self.find_pids = capture.running_pids
        self.pid_patch = patch.object(capture, "running_pids", return_value=set())
        self.pid_patch.start()
        self.addCleanup(self.pid_patch.stop)
        self.launcher = MagicMock()
        self.popen = patch.object(capture.subprocess, "Popen")
        self.mock_popen = self.popen.start()
        self.addCleanup(self.popen.stop)
        self.mock_popen.return_value.__enter__.return_value = self.launcher

    def test_launches_the_bundle_through_launchservices_and_retains_png(self):
        def finish(**_):
            self.output.write_bytes(b"\x89PNG\r\n\x1a\nsynthetic unit fixture")
            return 0
        self.launcher.wait.side_effect = finish
        capture.capture(self.bundle, self.output, ("--dark",))
        command = self.mock_popen.call_args.args[0]
        self.assertEqual(command[:4], ["/usr/bin/open", "-n", "-W", str(self.bundle)])
        self.assertIn("--stderr", command)
        self.assertEqual(command[-1], "--dark")

    def test_an_old_capture_cannot_stand_in_for_a_missing_new_capture(self):
        self.output.write_bytes(b"\x89PNG\r\n\x1a\nold fixture")
        self.launcher.wait.return_value = 0
        with self.assertRaisesRegex(RuntimeError, "without a capture"):
            capture.capture(self.bundle, self.output)
        self.assertFalse(self.output.exists())

    def test_non_png_output_is_rejected(self):
        def finish(**_):
            self.output.write_text("not a native capture")
            return 0
        self.launcher.wait.side_effect = finish
        with self.assertRaisesRegex(RuntimeError, "did not write a PNG"):
            capture.capture(self.bundle, self.output)

    def test_timeout_samples_the_app_then_joins_the_launcher(self):
        self.launcher.wait.side_effect = [subprocess.TimeoutExpired("open", 30), 0]
        self.launcher.poll.return_value = None
        with patch.object(capture, "sample_and_stop") as stop:
            with self.assertRaises(subprocess.TimeoutExpired):
                capture.capture(self.bundle, self.output)
            self.assertEqual(stop.call_args.args[0], self.bundle / "Contents/MacOS/Jamkit")
        self.launcher.kill.assert_called_once()
        self.assertEqual(self.launcher.wait.call_count, 2)

    def test_sampling_only_kills_a_pid_still_matching_the_app(self):
        with patch.object(capture, "running_pids", side_effect=[{421}, {421}]), \
                patch.object(capture.subprocess, "run"), patch.object(capture.os, "kill") as kill:
            capture.sample_and_stop(self.bundle / "Contents/MacOS/Jamkit", self.output, None)
            kill.assert_called_once_with(421, signal.SIGKILL)
        with patch.object(capture, "running_pids", side_effect=[{421}, set()]), \
                patch.object(capture.subprocess, "run"), patch.object(capture.os, "kill") as kill:
            capture.sample_and_stop(self.bundle / "Contents/MacOS/Jamkit", self.output, None)
            kill.assert_not_called()

    def test_preexisting_application_instances_are_never_stopped(self):
        with patch.object(capture, "running_pids", side_effect=[{421, 422}, {421, 422}]), \
                patch.object(capture.subprocess, "run"), patch.object(capture.os, "kill") as kill:
            capture.sample_and_stop(self.bundle / "Contents/MacOS/Jamkit", self.output, None, {421})
            kill.assert_called_once_with(422, signal.SIGKILL)

    def test_sampling_timeout_still_stops_matching_pids(self):
        with patch.object(capture, "running_pids", side_effect=[{421, 422}, {421, 422}, {422}]), \
                patch.object(capture.subprocess, "run", side_effect=subprocess.TimeoutExpired("sample", 20)), \
                patch.object(capture.os, "kill") as kill:
            capture.sample_and_stop(self.bundle / "Contents/MacOS/Jamkit", self.output, None)
            self.assertEqual(kill.call_count, 2)
            kill.assert_any_call(421, signal.SIGKILL)
            kill.assert_any_call(422, signal.SIGKILL)

    def test_process_match_is_anchored_to_the_exact_executable(self):
        with patch.object(capture.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "421\n", "")) as run:
            self.assertEqual(self.find_pids(self.bundle / "Contents/MacOS/Jamkit"), {421})
            pattern = run.call_args.args[0][-1]
            self.assertTrue(pattern.startswith("^"))
            self.assertTrue(pattern.endswith("( |$)"))


if __name__ == "__main__":
    unittest.main()
