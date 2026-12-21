<?php

declare(strict_types=1);

namespace Vber;

use Vber\Exception\WebhookVerificationException;
use Vber\Object\WebhookEvent;

/** Webhook signature verification (X-Vber-Signature). */
final class Webhooks
{
    public const SIGNATURE_HEADER = 'X-Vber-Signature';

    /** @param list<string>|string|null $secret default: VBER_WEBHOOK_SECRET */
    public function __construct(private readonly array|string|null $secret = null)
    {
    }

    /**
     * Verifies `t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>` over the RAW body (one v1 per
     * active secret during a rotation) and parses the event. $signature is the header value or the
     * request headers. Deliveries are at-least-once: de-duplicate on X-Event-Id (= event id).
     *
     * @param string|array<string, string|list<string>> $signature
     * @param list<string>|string|null $secret
     */
    public static function verifyPayload(string $payload, string|array $signature, array|string|null $secret = null, int $tolerance = 300, ?int $now = null): WebhookEvent
    {
        $secret ??= getenv('VBER_WEBHOOK_SECRET') ?: null;
        $secrets = array_values(array_filter(is_array($secret) ? $secret : [$secret], static fn ($s) => is_string($s) && $s !== ''));
        if ($secrets === []) {
            throw new WebhookVerificationException('no webhook secret: pass one or set VBER_WEBHOOK_SECRET');
        }
        $header = is_string($signature) ? $signature : self::header($signature);
        if ($header === null || $header === '') {
            throw new WebhookVerificationException('missing ' . self::SIGNATURE_HEADER . ' header');
        }
        $ts = null;
        $candidates = [];
        foreach (explode(',', $header) as $part) {
            [$k, $v] = array_pad(explode('=', trim($part), 2), 2, '');
            if ($k === 't') {
                $ts = $v;
            } elseif ($k === 'v1' && $v !== '') {
                $candidates[] = strtolower($v);
            }
        }
        if ($ts === null || !ctype_digit($ts) || $candidates === []) {
            throw new WebhookVerificationException('malformed signature header');
        }
        $now ??= time();
        if ($tolerance > 0 && abs($now - (int) $ts) > $tolerance) {
            throw new WebhookVerificationException('signature timestamp is outside the tolerance (replayed or clock skew)');
        }
        $ok = false;
        foreach ($secrets as $s) {
            $expected = hash_hmac('sha256', $ts . '.' . $payload, $s);
            foreach ($candidates as $c) {
                $ok = hash_equals($expected, $c) || $ok;
            }
        }
        if (!$ok) {
            throw new WebhookVerificationException('signature does not match');
        }
        $data = json_decode($payload, true);
        if (!is_array($data)) {
            throw new WebhookVerificationException('the signed body is not JSON');
        }
        return WebhookEvent::from($data);
    }

    /** A signature header for $payload — for tests of your own webhook handler. */
    public static function sign(string $payload, string $secret, ?int $timestamp = null): string
    {
        $ts = (string) ($timestamp ?? time());
        return "t=$ts,v1=" . hash_hmac('sha256', $ts . '.' . $payload, $secret);
    }

    /** @param string|array<string, string|list<string>> $signature */
    public function verify(string $payload, string|array $signature, int $tolerance = 300, ?int $now = null): WebhookEvent
    {
        return self::verifyPayload($payload, $signature, $this->secret, $tolerance, $now);
    }

    /** @param array<string, string|list<string>> $headers */
    private static function header(array $headers): ?string
    {
        foreach ($headers as $name => $value) {
            if (strtolower((string) $name) === strtolower(self::SIGNATURE_HEADER)) {
                return is_array($value) ? implode(',', $value) : $value;
            }
        }
        return null;
    }
}
