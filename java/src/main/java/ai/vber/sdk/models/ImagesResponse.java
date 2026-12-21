package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** The OpenAI image shape plus the charge. */
public final class ImagesResponse extends ApiObject {
    private long created;
    private List<ImageData> data;
    private Map<String, Object> usage;
    private String cost;
    private String currency;

    public long created() { return created; }
    public List<ImageData> data() { return data; }
    public Map<String, Object> usage() { return usage; }
    public String cost() { return cost; }
    public String currency() { return currency; }

    /** One image: a CDN url or base64 bytes. */
    public static final class ImageData extends ApiObject {
        private String url;
        private String b64Json;
        private String revisedPrompt;

        public String url() { return url; }
        public String b64Json() { return b64Json; }
        public String revisedPrompt() { return revisedPrompt; }
    }
}
