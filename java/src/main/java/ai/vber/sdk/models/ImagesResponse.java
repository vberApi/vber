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
        private String role;
        private Integer index;
        private String name;
        private String description;
        private List<Integer> box;
        private Integer width;
        private Integer height;

        public String url() { return url; }
        public String b64Json() { return b64Json; }
        public String revisedPrompt() { return revisedPrompt; }
        /** What the image is when a request returns more than its result ({@code base}, {@code layer}); null for the result itself. */
        public String role() { return role; }
        /** Place in the stack, 0 at the bottom; null when the images have no order. */
        public Integer index() { return index; }
        public String name() { return name; }
        public String description() { return description; }
        /** Where the image sits on the base image, in pixels: left, top, right, bottom. */
        public List<Integer> box() { return box; }
        public Integer width() { return width; }
        public Integer height() { return height; }
    }
}
