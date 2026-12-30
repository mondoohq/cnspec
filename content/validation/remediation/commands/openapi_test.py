# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1
#
# Unit tests for the spec mount resolution in openapi.py.
#
# Run: python3 -m unittest discover -s content/validation/remediation/commands -p "*_test.py"

import unittest

from openapi import _spec_mount


class SpecMountTest(unittest.TestCase):
    def test_server_path(self):
        spec = {"servers": [{"url": "https://api.example.com/v2/"}]}
        self.assertEqual(_spec_mount(spec), "/v2")

    def test_relative_server_url(self):
        self.assertEqual(_spec_mount({"servers": [{"url": "/api"}]}), "/api")

    def test_templated_server_url_uses_variable_defaults(self):
        spec = {
            "servers": [{
                "url": "https://api.meraki.com/{basePath}",
                "variables": {"basePath": {"default": "api/v1"}},
            }],
        }
        self.assertEqual(_spec_mount(spec), "/api/v1")

    def test_templated_host_without_path(self):
        spec = {
            "servers": [{
                "url": "https://{yourOktaDomain}",
                "variables": {"yourOktaDomain": {"default": "example.okta.com"}},
            }],
        }
        self.assertEqual(_spec_mount(spec), "")

    def test_swagger_base_path(self):
        self.assertEqual(_spec_mount({"basePath": "/api/"}), "/api")


if __name__ == "__main__":
    unittest.main()
