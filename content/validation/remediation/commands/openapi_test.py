# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1
#
# Unit tests for openapi.py: spec mount resolution, the OpenSearch entry
# against its checked-in spec, and that every registered policy is read.
#
# Run: python3 -m unittest discover -s content/validation/remediation/commands -p "*_test.py"

import unittest

from common import CONTENT_DIR, extract_command_sources, split_commands
from openapi import (
    API_PROVIDERS,
    _index_spec_paths,
    _load_spec,
    _spec_mount,
    parse_api_curl,
    validate_api_curl,
)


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


class OpenSearchProviderTest(unittest.TestCase):
    """The OpenSearch entry against its checked-in spec. Each call is the
    shape mondoo-opensearch-security uses, with one thing changed where the
    case expects a failure."""

    @classmethod
    def setUpClass(cls):
        cls.provider = API_PROVIDERS["opensearch"]
        cls.specs = []
        for source in cls.provider["specs"]:
            spec = _load_spec(source)
            cls.specs.append((spec, _spec_mount(spec), _index_spec_paths(spec)))

    def validate(self, method, path, body=None):
        return validate_api_curl(method, path, body, self.provider, self.specs)

    def test_role_mapping_update_from_the_policy_passes(self):
        ok, errors = self.validate(
            "PUT", "/_plugins/_security/api/rolesmapping/all_access",
            '{"users":["ops-admin"],"backend_roles":["opensearch-admins"]}',
        )
        self.assertTrue(ok, errors)

    def test_misspelled_endpoint_fails(self):
        ok, errors = self.validate("GET", "/_plugins/_security/api/rolemapping")
        self.assertFalse(ok)
        self.assertIn("unknown API path", errors[0])

    def test_unsupported_method_fails(self):
        ok, errors = self.validate("POST", "/_plugins/_security/api/ssl/http/reloadcerts")
        self.assertFalse(ok)
        self.assertIn("method 'POST' not supported", errors[0])

    def test_unknown_body_property_fails(self):
        ok, errors = self.validate(
            "PUT", "/_plugins/_security/api/rolesmapping/all_access",
            '{"user":["ops-admin"]}',
        )
        self.assertFalse(ok)
        self.assertIn("unknown property 'user'", errors[0])


class RegisteredPoliciesAreReadTest(unittest.TestCase):
    """A registry entry whose policy yields no call against its host checks
    nothing while reporting the policy clean. That is how the OpenSearch
    policy, whose blocks are all `|-` scalars, would have looked."""

    def test_every_registered_policy_has_calls_against_its_host(self):
        for name, provider in API_PROVIDERS.items():
            for policy in provider["policies"]:
                with self.subTest(provider=name, policy=policy):
                    content = (CONTENT_DIR / policy).read_text()
                    blocks = extract_command_sources(
                        content,
                        include_audit=True,
                        remediation_ids=provider.get("remediation_ids", ("cli",)),
                    )
                    calls = [
                        cmd
                        for text, line, _, _ in blocks
                        for cmd, _ in split_commands(text, "curl", line)
                        if parse_api_curl(cmd, provider["host"]) is not None
                    ]
                    self.assertTrue(calls, f"no curl call against {provider['host']}")
