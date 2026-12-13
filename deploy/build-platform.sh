# Source after defining compose(). Only build the default tags; image overrides
# (including digest pins from an existing .env) are pulled/reused by Compose.
build_platform() {
    images=$(compose config --images)
    for service in identity-provider gateway file-service push-service; do
        if printf '%s\n' "$images" | grep -Fxq "$1-$service:local"; then
            compose build "$service"
        fi
    done
}
