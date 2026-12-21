package ai.vber.sdk.params;

/** Paging of GET /v1/videos. */
public final class VideoListParams extends Params<VideoListParams> {
    public VideoListParams after(String value) {
        return put("after", value);
    }

    public VideoListParams limit(Integer value) {
        return put("limit", value);
    }

    /** asc or desc (default). */
    public VideoListParams order(String value) {
        return put("order", value);
    }
}
