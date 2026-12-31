# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1
#
# Unit tests for the AWS CLI checks in aws.py: the boolean flags, the required
# parameters, and the command index the grammar is read from.
#
# Run: python3 -m unittest discover -s content/validation/remediation/commands -p "*_test.py"

import sqlite3
import unittest

from aws import (
    AWS_GLOBAL_BOOLEAN_FLAGS,
    _load_aws_service_ops,
    _missing_required_flags,
    boolean_flag_value_errors,
    validate_aws_command,
)

TRAIL_BOOLEANS = {"--include-shadow-trails", "--no-include-shadow-trails"} | AWS_GLOBAL_BOOLEAN_FLAGS


class BooleanFlagValueTest(unittest.TestCase):
    def test_value_after_boolean_flag_fails(self):
        # The CLI rejects this with `Unknown options: false`.
        errors = boolean_flag_value_errors(
            "aws cloudtrail describe-trails --include-shadow-trails false --query 'trailList[]'",
            TRAIL_BOOLEANS,
        )
        self.assertEqual(errors, ["boolean flag '--include-shadow-trails' takes no value, got 'false'"])

    def test_equals_value_fails(self):
        errors = boolean_flag_value_errors(
            "aws cloudtrail describe-trails --include-shadow-trails=false", TRAIL_BOOLEANS
        )
        self.assertEqual(len(errors), 1)

    def test_negated_form_passes(self):
        self.assertEqual(
            boolean_flag_value_errors(
                "aws cloudtrail describe-trails --no-include-shadow-trails --query 'trailList[]'",
                TRAIL_BOOLEANS,
            ),
            [],
        )

    def test_boolean_flag_last_or_before_pipe_passes(self):
        self.assertEqual(
            boolean_flag_value_errors("aws cloudtrail describe-trails --include-shadow-trails", TRAIL_BOOLEANS),
            [],
        )
        self.assertEqual(
            boolean_flag_value_errors(
                "aws cloudtrail describe-trails --no-paginate | jq '.trailList'", TRAIL_BOOLEANS
            ),
            [],
        )

    def test_value_flag_is_not_checked(self):
        self.assertEqual(
            boolean_flag_value_errors("aws cloudtrail describe-trails --output json", TRAIL_BOOLEANS),
            [],
        )


class CommandIndexTest(unittest.TestCase):
    """Reads an index with the two tables of the one AWS CLI v2 ships."""

    def setUp(self):
        self.index = sqlite3.connect(":memory:")
        self.addCleanup(self.index.close)
        self.index.execute("CREATE TABLE command_table (command, full_name, parent)")
        self.index.execute(
            "CREATE TABLE param_table (argname, type_name, command, parent, positional_arg, required)"
        )
        self.index.executemany(
            "INSERT INTO command_table VALUES (?, NULL, ?)",
            [("update-cluster-version", "aws.eks"), ("cp", "aws.s3"), ("terminate-clusters", "aws.emr")],
        )
        self.index.executemany(
            "INSERT INTO param_table VALUES (?, ?, ?, ?, ?, ?)",
            [
                ("name", "string", "update-cluster-version", "aws.eks", "0", 1),
                ("kubernetes-version", "string", "update-cluster-version", "aws.eks", "0", 1),
                ("force", "boolean", "update-cluster-version", "aws.eks", "0", 0),
                ("no-force", "boolean", "update-cluster-version", "aws.eks", "0", 0),
                ("paths", "string", "cp", "aws.s3", "1", 1),
                ("recursive", "boolean", "cp", "aws.s3", "0", 0),
                ("cluster-ids", "list", "terminate-clusters", "aws.emr", "0", 1),
            ],
        )

    def test_flags_are_the_ones_the_cli_exposes(self):
        subcommands, flags, required, booleans = _load_aws_service_ops(self.index, "eks")
        self.assertEqual(subcommands, ["update-cluster-version"])
        self.assertEqual(
            flags["update-cluster-version"], ["--force", "--kubernetes-version", "--name", "--no-force"]
        )
        self.assertEqual(required["update-cluster-version"], ["--kubernetes-version", "--name"])
        self.assertEqual(booleans["update-cluster-version"], ["--force", "--no-force"])

    def test_positional_argument_is_no_flag_and_leaves_the_boolean_map(self):
        _, flags, required, booleans = _load_aws_service_ops(self.index, "s3")
        self.assertEqual(flags["cp"], ["--recursive"])
        self.assertEqual(required["cp"], [])
        self.assertNotIn("cp", booleans)

    def test_unknown_service_is_empty(self):
        self.assertEqual(_load_aws_service_ops(self.index, "nope"), ([], {}, {}, {}))

    def test_api_operation_the_cli_replaces_is_rejected(self):
        subcommands, flags, required, _ = _load_aws_service_ops(self.index, "emr")
        commands = {"emr": subcommands, "emr terminate-clusters": flags["terminate-clusters"]}
        self.assertEqual(
            validate_aws_command("emr", "terminate-job-flows", ["--job-flow-ids"], commands),
            (False, ["unknown subcommand 'emr terminate-job-flows'"]),
        )
        self.assertEqual(
            validate_aws_command(
                "emr",
                "terminate-clusters",
                ["--cluster-ids"],
                commands,
                {"emr terminate-clusters": required["terminate-clusters"]},
            ),
            (True, []),
        )


class RequiredFlagTest(unittest.TestCase):
    REQUIRED = {"ec2 delete-network-acl-entry": ["--egress"], "rds x": ["--public"]}

    def test_renamed_negated_form_counts(self):
        for flags in (["--egress"], ["--ingress"]):
            self.assertEqual(
                _missing_required_flags("ec2 delete-network-acl-entry", flags, self.REQUIRED), []
            )

    def test_negated_form_counts(self):
        self.assertEqual(_missing_required_flags("rds x", ["--no-public"], self.REQUIRED), [])

    def test_missing_is_reported(self):
        self.assertEqual(_missing_required_flags("rds x", ["--other"], self.REQUIRED), ["--public"])


if __name__ == "__main__":
    unittest.main()
