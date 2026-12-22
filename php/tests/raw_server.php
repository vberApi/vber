<?php

declare(strict_types=1);

// A socket server for RawServer: answers the n-th connection with the n-th scripted reply, then
// closes it, or keeps it open without another byte (stall). Requests are appended to the log.
[, $script, $log] = $argv;
$replies = json_decode((string) file_get_contents($script), true, 512, JSON_THROW_ON_ERROR);
$server = stream_socket_server('tcp://127.0.0.1:0');
echo parse_url('tcp://' . stream_socket_get_name($server, false), PHP_URL_PORT), "\n";
$open = [];
for ($i = 0; ; $i++) {
    $conn = stream_socket_accept($server, 60);
    if ($conn === false) {
        exit;
    }
    $request = '';
    while (!str_contains($request, "\r\n\r\n")) {
        $request .= fread($conn, 8192);
    }
    preg_match('/content-length: (\d+)/i', $request, $m);
    while (strlen($request) - strpos($request, "\r\n\r\n") - 4 < (int) ($m[1] ?? 0)) {
        $request .= fread($conn, 8192);
    }
    file_put_contents($log, json_encode($request) . "\n", FILE_APPEND);
    $reply = $replies[min($i, count($replies) - 1)];
    usleep((int) (($reply['delay'] ?? 0) * 1e6));
    fwrite($conn, base64_decode($reply['raw']));
    if ($reply['stall']) {
        $open[] = $conn;
    } else {
        usleep(50000); // the bytes sent arrive before the end of the connection does
        fclose($conn);
    }
}
