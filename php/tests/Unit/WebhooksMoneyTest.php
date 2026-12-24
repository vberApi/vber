<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use PHPUnit\Framework\TestCase;
use Vber\Core\Sse;
use Vber\Exception\WebhookVerificationException;
use Vber\Money;
use Vber\Tests\Support;
use Vber\Webhooks;

final class WebhooksMoneyTest extends TestCase
{
    /** @return array<string, mixed> */
    private static function v(): array
    {
        return json_decode((string) file_get_contents(__DIR__ . '/../../../fixtures/webhook.json'), true);
    }

    public function testVector(): void
    {
        $v = self::v();
        $ev = Webhooks::verifyPayload($v['body'], $v['signature'], $v['secret'], now: $v['timestamp']);
        $this->assertSame($v['event_id'], $ev->id);
        $this->assertSame('task.succeeded', $ev->type);
        $this->assertSame('succeeded', $ev->task()->status);
        Webhooks::verifyPayload($v['body'], ['X-Vber-Signature' => $v['signature']], $v['secret'], now: $v['timestamp']);
        Webhooks::verifyPayload($v['body'], ['x-vber-signature' => [$v['signature']]], $v['secret'], now: $v['timestamp']);
        Webhooks::verifyPayload($v['body'], $v['signature_rotating'], $v['secret'], now: $v['timestamp']);
        Webhooks::verifyPayload($v['body'], $v['signature_rotating'], $v['retired_secret'], now: $v['timestamp']);
        Webhooks::verifyPayload($v['body'], $v['signature'], ['whsec_other', $v['secret']], now: $v['timestamp']);
        $this->assertSame($v['signature'], Webhooks::sign($v['body'], $v['secret'], $v['timestamp']));
        $this->assertSame($v['event_id'], (new Webhooks($v['secret']))->verify($v['body'], $v['signature'], now: $v['timestamp'])->id);
        Webhooks::verifyPayload($v['body'], $v['signature'], $v['secret'], tolerance: 0, now: $v['timestamp'] + 10_000);
    }

    public function testRejections(): void
    {
        $v = self::v();
        $bad = [
            [$v['body'], $v['signature_tampered'], $v['secret'], $v['timestamp']],
            [$v['body'] . ' ', $v['signature'], $v['secret'], $v['timestamp']],
            [$v['body'], $v['signature'], 'whsec_wrong', $v['timestamp']],
            [$v['body'], $v['signature'], $v['secret'], $v['timestamp'] + 301],
            [$v['body'], '', $v['secret'], $v['timestamp']],
            [$v['body'], 'v1=abc', $v['secret'], $v['timestamp']],
            [$v['body'], $v['signature'], [], $v['timestamp']],
        ];
        foreach ($bad as $i => [$body, $sig, $secret, $now]) {
            try {
                Webhooks::verifyPayload($body, $sig, $secret, now: $now);
                $this->fail("case $i accepted");
            } catch (WebhookVerificationException) {
                $this->addToAssertionCount(1);
            }
        }
    }

    public function testMoneyOutOfRangeIsAnInvalidArgument(): void
    {
        $this->expectException(\InvalidArgumentException::class);
        Money::toNanoUsd('9999999999');
    }

    public function testMoney(): void
    {
        $this->assertSame(1_395_500_000, Money::toNanoUsd('1.3955'));
        $this->assertSame(128_965_200, Money::toNanoUsd('0.1289652'));
        $this->assertSame(-4_231_000_000, Money::toNanoUsd('-4.2310'));
        $this->assertSame('1.3955', Money::formatUsd(1_395_400_001));
        $this->assertSame('0.0000', Money::formatUsd(0));
        $this->assertSame('-4.2310', Money::formatUsd(-4_231_000_000));
        $this->assertSame('1.6307', Money::formatUsd(array_sum(array_map([Money::class, 'toNanoUsd'], ['0.2351', '0.0001', '1.3955']))));
        $this->expectException(\InvalidArgumentException::class);
        Money::toNanoUsd('1e3');
    }

    public function testSseParser(): void
    {
        $p = new Sse();
        $out = [];
        foreach ([": keep-alive\r\n", "event: message_start\r", "\ndata: {\"a\":", "1}\r\n\r\n", "data: line1\ndata: line2\n\n", 'data: tail'] as $chunk) {
            $out = array_merge($out, $p->feed($chunk));
        }
        $out = array_merge($out, $p->close());
        $this->assertSame([['message_start', '{"a":1}'], [null, "line1\nline2"], [null, 'tail']], array_map(fn ($e) => [$e['event'], $e['data']], $out));
    }

    public function testVersion(): void
    {
        $this->assertSame('0.3.0', \Vber\Version::VERSION);
        $this->assertSame('0.3.0', json_decode((string) file_get_contents(__DIR__ . '/../../composer.json'), true)['version']);
        $this->assertNotEmpty(Support::KEY);
    }
}
