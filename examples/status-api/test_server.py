import json
import os
import threading
import unittest
from http.server import ThreadingHTTPServer
from unittest.mock import patch
from urllib.error import HTTPError
from urllib.request import urlopen

from server import Handler


class ServiceTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()
        cls.url = f"http://127.0.0.1:{cls.server.server_port}"

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join()

    def get(self, path):
        with urlopen(self.url + path, timeout=2) as response:
            self.assertEqual(response.status, 200)
            self.assertEqual(response.headers["Content-Type"], "application/json")
            return json.load(response)

    def test_health(self):
        self.assertEqual(self.get("/live"), {"status": "healthy"})
        self.assertEqual(self.get("/readyz"), {"status": "ready"})

    def test_release_identity(self):
        with patch.dict(os.environ, {"APP_COMMIT_SHA": "a" * 40}):
            self.assertEqual(self.get("/release")["commit"], "a" * 40)

    def test_service_response(self):
        self.assertEqual(self.get("/")["service"], "status-api")

    def test_unknown_route(self):
        with self.assertRaises(HTTPError) as error:
            self.get("/missing")
        self.assertEqual(error.exception.code, 404)
        self.assertEqual(json.load(error.exception), {"error": "not found"})


if __name__ == "__main__":
    unittest.main()
