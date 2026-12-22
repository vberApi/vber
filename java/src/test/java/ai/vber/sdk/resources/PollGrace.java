package ai.vber.sdk.resources;

import java.time.Duration;

/** Test access to how long tasks().await and tasks().run poll without a good answer. */
public final class PollGrace {
    private PollGrace() {
    }

    public static void set(Resources.Tasks tasks, Duration d) {
        tasks.pollGrace = d;
    }
}
