package ai.vber.sdk;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Exact money helpers: USD decimal strings and integer nano-dollars. Never use floats for money. */
public final class Money {
    private static final Pattern AMOUNT = Pattern.compile("^(-)?(\\d{1,10})(?:\\.(\\d{1,9}))?$");
    private static final long NANO = 1_000_000_000L;
    private static final long STEP = 100_000L; // $0.0001

    private Money() {
    }

    /** {@code toNanoUsd("1.3955") == 1_395_500_000L}: parse a cost, balance or price exactly. */
    public static long toNanoUsd(String amount) {
        Matcher m = AMOUNT.matcher(amount.trim());
        if (!m.matches()) {
            throw new IllegalArgumentException("not a USD amount: " + amount);
        }
        String frac = m.group(3) == null ? "" : m.group(3);
        try {
            long v = Math.addExact(Math.multiplyExact(Long.parseLong(m.group(2)), NANO), Long.parseLong((frac + "000000000").substring(0, 9)));
            return m.group(1) != null ? -v : v;
        } catch (ArithmeticException | NumberFormatException e) {
            throw new IllegalArgumentException("USD amount out of range: " + amount, e);
        }
    }

    /** Formats like the platform: 4 decimals, rounded up to the next $0.0001 (towards +inf). */
    public static String formatUsd(long nano) {
        long units = nano / STEP;
        if (nano % STEP != 0 && nano > 0) {
            units++;
        }
        String sign = units < 0 ? "-" : "";
        units = Math.abs(units);
        return String.format(java.util.Locale.ROOT, "%s%d.%04d", sign, units / 10_000, units % 10_000);
    }
}
