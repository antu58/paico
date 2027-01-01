.PHONY: check check-selectors check-skills
check:
	python3 scripts/check/check_eng_structure.py --dir .
	python3 -B scripts/check/check_public_boundary.py --dir .
	python3 -B scripts/check/validate_tests.py --strict
	python3 -B tests/check_release_exit.py
	python3 -B tests/run.py api --dry-run
	cd tests && python3 -B -m unittest shared.test_e2e_harness shared.test_eval_harness chat.api.test_dev extensions.api.test_draw devices.api.test_secret_replay operations.api.test_redis_auth
	python3 -B -m unittest discover -s deploy -p 'test_*.py'
	python3 -B -m unittest discover -s scripts -p 'test_*.py'
	go test -count=1 -v ./server -run '^(TestRecommendedSkillRoots|TestRecommendedEngineeringPackages|TestPaicoDesignRecommendedPackage|TestSkillTagsMetadataList)$$'

# Requires desktop build and Playwright; no browser launch.
check-selectors:
	cd tests && python3 -B -m unittest shared.test_selection

check-skills:
	@test -n "$$SKIFF_TEST_DATABASE_URL" || { echo '需要独立的临时 PostgreSQL 测试库'; exit 1; }
	go test -count=1 -v ./server -run 'Recommended|DesignSeed|SkillTags|PlatformSkillsIsolationAndCopy|PaiBootstrapAndCleanup|RegionalWorkspace'
