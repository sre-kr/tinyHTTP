.PHONY: up down health test crash-test

up:
	docker compose up -d --build --wait

down:
	docker compose down

health:
	@docker compose exec -T tinyhttp /tinyhttp -healthcheck

test:
	docker compose run --build --rm -T tests

crash-test:
	@sh scripts/crash-test.sh
