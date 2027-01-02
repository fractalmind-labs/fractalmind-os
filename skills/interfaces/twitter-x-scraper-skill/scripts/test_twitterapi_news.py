import io
import os
import unittest
import urllib.error
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import twitterapi_news as news


@patch.dict(os.environ, {"TWITTERAPI_IO_KEY": "old", "BLIPBIRD_API_KEY": "new"}, clear=True)
class NewsTest(unittest.TestCase):
    def config(self, *args):
        opts = news.build_parser().parse_args(["--env-file", os.devnull, *args, "user-lookup"])
        return news._require_config(opts)[0]

    def test_explicit_provider_ignores_legacy_host(self):
        os.environ["TWITTERAPI_IO_BASE_URL"] = "https://custom.example"
        self.assertEqual(self.config().base_url, "https://custom.example")
        cfg = self.config("--provider", "blipbird")
        with patch("urllib.request.urlopen", return_value=io.BytesIO(b'{"tweets":[]}')) as send:
            news._api_get(cfg, "/twitter/tweet/advanced_search", {"cursor": "a+b"})
        req = send.call_args.args[0]
        self.assertEqual(req.host, "api.blipbird.com")
        self.assertEqual(req.get_header("X-api-key"), "new")
        self.assertNotIn("X-api-key", req.headers)
        self.assertEqual(parse_qs(urlsplit(req.full_url).query)["cursor"], ["a+b"])

    def test_no_credential_reuse(self):
        del os.environ["BLIPBIRD_API_KEY"]
        for args in [("--provider", "blipbird"), ("--base-url", news.BLIPBIRD_URL)]:
            with self.assertRaises(news.TwitterApiNewsError):
                self.config(*args)

    def test_failures_are_not_empty_news(self):
        err = urllib.error.HTTPError("url", 410, "Gone", {}, None)
        with patch("urllib.request.urlopen", side_effect=err) as send:
            with self.assertRaisesRegex(news.TwitterApiNewsError, "410"):
                news._api_get(self.config(), "/twitter/user/last_tweets", {})
            send.assert_called_once()
        with patch("urllib.request.urlopen", return_value=io.BytesIO(b'{"status":"error","tweets":[]}')):
            with self.assertRaises(news.TwitterApiNewsError):
                news._api_get(self.config("--provider", "blipbird"), "/twitter/user/last_tweets", {})
