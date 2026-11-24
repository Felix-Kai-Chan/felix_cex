# FELIX CEX — 测试入口（Makefile 薄封装）
#
# 唯一实现位于 test/run_all_tests.sh，本 Makefile 只做易于记忆的别名，避免重复实现逻辑。

.PHONY: test test-unit test-integration test-e2e test-concurrency test-performance \
        test-mixed test-recovery test-security test-all test-help

test:            ## 默认快速测试（unit + frontend）
	@./test/run_all_tests.sh

test-unit:
	@./test/run_all_tests.sh unit

test-integration:
	@./test/run_all_tests.sh integration

test-e2e:
	@./test/run_all_tests.sh e2e

test-concurrency:
	@./test/run_all_tests.sh concurrency

test-performance:
	@./test/run_all_tests.sh performance

test-mixed:
	@./test/run_all_tests.sh mixed

test-recovery:
	@./test/run_all_tests.sh recovery

test-security:
	@./test/run_all_tests.sh security

test-all:
	@./test/run_all_tests.sh all

test-help:
	@./test/run_all_tests.sh --help
