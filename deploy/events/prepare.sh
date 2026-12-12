# Source from up.sh after defining compose(). One tool image is used twice:
# render the private config before broker startup, then let Compose apply the
# stream/durable as a one-shot dependency of Core. Never expose NATS ports.
prepare_event_broker() {
    compose build event-init
    compose -f ../events/render.yml run --rm --no-deps event-init
    compose up -d --no-deps --wait event-broker
    compose kill -s HUP event-broker  # also apply credential changes on an existing broker
}
