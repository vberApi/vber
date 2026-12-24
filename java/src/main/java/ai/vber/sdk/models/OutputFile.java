package ai.vber.sdk.models;

import ai.vber.sdk.FileInput;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** One result file of a task ({@link Task#outputFiles()}). */
public final class OutputFile {
    private static final List<String> MAIN = List.of("model_url", "model_urls", "video_url", "video_urls");
    private static final Pattern STILL = Pattern.compile("thumbnail|last_frame|preview|cover");
    private static final String[][] KINDS = {
        {"image", "thumbnail|frame|preview|cover|image"}, {"video", "video"}, {"audio", "audio"}, {"3d", "model"}};
    private static final Pattern ROLE = Pattern.compile("last_frame|thumbnail");
    private static final Pattern EXTENSION = Pattern.compile("[A-Za-z0-9]{1,10}");
    private static final Pattern DEVICE = Pattern.compile("(con|prn|aux|nul|com[0-9]|lpt[0-9])(\\..*)?", Pattern.CASE_INSENSITIVE);

    private final String url;
    private final String type;
    private final String role;
    private final String format;
    private final String name;
    private final Integer index;
    private final String contentType;
    private final Long size;
    private final String filename;

    private OutputFile(String url, Map<?, ?> info, String filename) {
        this.url = url;
        this.type = text(info.get("type"));
        this.role = text(info.get("role"));
        this.format = text(info.get("format"));
        this.name = text(info.get("name"));
        this.index = index(info);
        this.contentType = text(info.get("content_type"));
        Object bytes = info.get("size");
        this.size = (bytes instanceof Integer || bytes instanceof Long) && ((Number) bytes).longValue() >= 0 ? ((Number) bytes).longValue() : null;
        this.filename = filename;
    }

    public String url() { return url; }
    /** image, video, audio or 3d; {@code null} when nothing says. */
    public String type() { return type; }
    /**
     * What the file is beside the result (texture, material, layer, preview …); {@code null} for the
     * result itself. New roles can appear.
     */
    public String role() { return role; }
    /** The file extension without the dot (glb, png …); {@code null} when nothing says. */
    public String format() { return format; }
    /** Which one: of a texture base_color, of an animation its name. */
    public String name() { return name; }
    /** Its place among files of its kind, from 0; {@code null} when it has none. */
    public Integer index() { return index; }
    /**
     * The MIME type of its bytes. It can differ from the extension: a texture keeps the name its model
     * refers to, whatever kind of image it holds. {@code null} when nothing says.
     */
    public String contentType() { return contentType; }
    /** Its size in bytes; {@code null} when nothing says. */
    public Long size() { return size; }
    /**
     * The name to save it under, unique within the task and safe on every system. Files that refer to
     * each other by name (an OBJ, its MTL, the textures) keep the names the API gives them.
     */
    public String filename() { return filename; }

    @Override
    public String toString() { return "OutputFile[" + filename + ", " + url + "]"; }

    static List<OutputFile> of(Map<String, Object> output) {
        Map<?, ?> root = output == null ? Map.of() : output;
        Map<String, Map<?, ?>> listed = new HashMap<>();
        if (root.get("outputs") instanceof List) {
            for (Object entry : (List<?>) root.get("outputs")) {
                if (entry instanceof Map && isUrl(((Map<?, ?>) entry).get("url"))) {
                    listed.putIfAbsent((String) ((Map<?, ?>) entry).get("url"), (Map<?, ?>) entry);
                }
            }
        }
        Map<Object, String> formats = new HashMap<>();
        if (root.get("model_urls") instanceof Map) {
            ((Map<?, ?>) root.get("model_urls")).forEach((format, url) -> formats.put(url, String.valueOf(format)));
        }
        Map<String, Map<Object, Object>> found = new LinkedHashMap<>();
        walk(root, "", listed, formats, found);

        Set<String> taken = new HashSet<>();
        Map<String, String> names = new HashMap<>();
        // The names the API gives come first: the files that use them refer to each other.
        found.forEach((url, info) -> {
            String given = safe(text(info.get("filename")));
            if (!given.isEmpty()) {
                names.put(url, unique(given, taken));
            }
        });
        List<OutputFile> files = new ArrayList<>();
        found.forEach((url, info) -> {
            String filename = names.get(url);
            files.add(new OutputFile(url, info, filename != null ? filename : unique(generated(info), taken)));
        });
        return List.copyOf(files);
    }

    private static void walk(Object v, String member, Map<String, Map<?, ?>> listed, Map<Object, String> formats,
            Map<String, Map<Object, Object>> found) {
        if (isUrl(v)) {
            String url = (String) v;
            if (!found.containsKey(url)) {
                Map<Object, Object> info = new HashMap<>(listed.containsKey(url) ? listed.get(url) : fromMember(member));
                String format = extension(info.get("format"));
                format = format != null ? format : extension(formats.get(url));
                format = format != null ? format : urlExtension(url);
                String byType = FileInput.extension(text(info.get("content_type")));
                info.put("format", format != null || byType.isEmpty() ? format : byType.substring(1));
                found.put(url, info);
            }
        } else if (v instanceof List) {
            ((List<?>) v).forEach(x -> walk(x, member, listed, formats, found));
        } else if (v instanceof Map) {
            ((Map<?, ?>) v).entrySet().stream()
                    .filter(e -> !"text".equals(e.getKey()) && !"description".equals(e.getKey()))
                    .sorted(Comparator.comparingInt((Map.Entry<?, ?> e) -> rank(String.valueOf(e.getKey())))
                            .thenComparing(e -> String.valueOf(e.getKey())))
                    .forEach(e -> walk(e.getValue(), member.isEmpty() ? String.valueOf(e.getKey()) : member, listed, formats, found));
        }
    }

    /** What the name of a member says of its files. */
    private static Map<String, String> fromMember(String member) {
        Map<String, String> info = new HashMap<>();
        Arrays.stream(KINDS).filter(k -> Pattern.compile(k[1]).matcher(member).find()).findFirst().ifPresent(k -> info.put("type", k[0]));
        Matcher role = ROLE.matcher(member);
        if (role.find()) {
            info.put("role", role.group());
        }
        return info;
    }

    /** The main artefact first, then the list of every file, the stills last. */
    private static int rank(String member) {
        int main = MAIN.indexOf(member);
        if (main >= 0) {
            return main;
        }
        return "outputs".equals(member) ? 20 : STILL.matcher(member).find() ? 30 : 10;
    }

    private static String generated(Map<?, ?> info) {
        String type = text(info.get("type"));
        String role = text(info.get("role"));
        String stem = slug(role != null ? role : "3d".equals(type) ? "model" : type);
        String name = stem.isEmpty() ? "file" : stem;
        String which = slug(text(info.get("name")));
        if (!which.isEmpty()) {
            name += "-" + which;
        }
        if (index(info) != null) {
            name += "-" + (index(info) + 1);
        }
        return info.get("format") == null ? name : name + "." + info.get("format");
    }

    private static String text(Object v) { return v instanceof String && !((String) v).isEmpty() ? (String) v : null; }

    private static Integer index(Map<?, ?> info) {
        Object v = info.get("index");
        return v instanceof Integer && (Integer) v >= 0 ? (Integer) v : null;
    }

    private static boolean isUrl(Object v) {
        return v instanceof String && (((String) v).regionMatches(true, 0, "https://", 0, 8) || ((String) v).regionMatches(true, 0, "http://", 0, 7));
    }

    private static String extension(Object v) {
        return v instanceof String && EXTENSION.matcher((String) v).matches() ? ((String) v).toLowerCase(Locale.ROOT) : null;
    }

    private static String urlExtension(String url) {
        String path = url.split("[?#]", 2)[0];
        String last = path.substring(path.lastIndexOf('/') + 1);
        return last.contains(".") ? extension(last.substring(last.lastIndexOf('.') + 1)) : null;
    }

    /**
     * A name the server gave, as one harmless file name: no folder, no hidden file, no device name.
     * Everything else stays: other files of the result refer to this one by exactly this name.
     */
    private static String safe(String name) {
        if (name == null) {
            return "";
        }
        String s = name.substring(Math.max(name.lastIndexOf('/'), name.lastIndexOf('\\')) + 1).replaceAll("[\\p{Cc}\\p{Cf}\uFFFD<>:\"|?*]", "_");
        s = s.substring(Math.max(0, s.length() - 240)).replaceAll("^[.\\- ]+|[. ]+$", "");
        return DEVICE.matcher(s).matches() ? "_" + s : s;
    }

    private static String slug(String v) {
        String s = v == null ? "" : v.replaceAll("[^A-Za-z0-9]+", "-");
        return s.substring(0, Math.min(60, s.length())).replaceAll("^-+|-+$", "");
    }

    /** name, or the first free name-2.ext, name-3.ext …; compared as a file system that ignores case does. */
    private static String unique(String name, Set<String> taken) {
        int dot = name.lastIndexOf('.') > 0 ? name.lastIndexOf('.') : name.length();
        String out = name;
        for (int n = 2; !taken.add(out.toLowerCase(Locale.ROOT)); n++) {
            out = name.substring(0, dot) + "-" + n + name.substring(dot);
        }
        return out;
    }
}
