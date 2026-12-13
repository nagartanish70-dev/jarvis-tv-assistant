package local.mitv.voice;

import ai.onnxruntime.OnnxTensor;
import ai.onnxruntime.OrtEnvironment;
import ai.onnxruntime.OrtSession;
import android.content.res.AssetManager;
import android.util.Base64;
import android.util.Log;
import org.json.JSONArray;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.text.Normalizer;
import java.util.*;

final class PassageRanker {
    private static final int TOKENS = 128;
    private static final int LIMIT = 9;
    private static final String ASSETS = "passage-ranker/";
    private final Map<String,Integer> vocab = new HashMap<>();
    private volatile OrtSession session;
    private OrtEnvironment environment;

    void load(AssetManager assets) {
        try {
            try (BufferedReader reader = new BufferedReader(new InputStreamReader(assets.open(ASSETS + "vocab.txt"), StandardCharsets.UTF_8))) {
                String token;
                while ((token = reader.readLine()) != null) vocab.put(token, vocab.size());
            }
            byte[] model;
            try (InputStream input = assets.open(ASSETS + "reranker.onnx"); ByteArrayOutputStream output = new ByteArrayOutputStream(4518068)) {
                byte[] buffer = new byte[32768];
                for (int n; (n = input.read(buffer)) != -1;) output.write(buffer, 0, n);
                model = output.toByteArray();
            }
            environment = OrtEnvironment.getEnvironment();
            try (OrtSession.SessionOptions options = new OrtSession.SessionOptions()) {
                options.setIntraOpNumThreads(2);
                options.setInterOpNumThreads(1);
                session = environment.createSession(model, options);
            }
            Log.i("MiVoice", "Local passage ranker ready");
        } catch (Exception | LinkageError error) {
            Log.w("MiVoice", "Local passage ranker could not initialize", error);
        }
    }

    String rank(String payload) throws Exception {
        OrtSession loaded = session;
        if (loaded == null || payload.length() > 14000) return "failed";
        JSONArray request = new JSONArray(new String(Base64.decode(payload, Base64.DEFAULT), StandardCharsets.UTF_8));
        int size = request.length() - 1;
        if (size < 1 || size > LIMIT) return "failed";
        long start = android.os.SystemClock.elapsedRealtime();
        long[][] ids = new long[size][TOKENS], mask = new long[size][TOKENS], type = new long[size][TOKENS];
        List<Integer> question = tokens(request.getString(0), 40);
        int width = 0;
        for (int i = 0; i < size; i++) {
            int position = 0;
            ids[i][position++] = vocab.get("[CLS]");
            for (int token : question) ids[i][position++] = token;
            ids[i][position++] = vocab.get("[SEP]");
            int split = position;
            for (int token : tokens(request.getString(i + 1), TOKENS - position - 1)) ids[i][position++] = token;
            ids[i][position++] = vocab.get("[SEP]");
            Arrays.fill(mask[i], 0, position, 1);
            Arrays.fill(type[i], split, position, 1);
            width = Math.max(width, position);
        }
        for (int i = 0; i < size; i++) {
            ids[i] = Arrays.copyOf(ids[i], width);
            mask[i] = Arrays.copyOf(mask[i], width);
            type[i] = Arrays.copyOf(type[i], width);
        }
        try (OnnxTensor input = OnnxTensor.createTensor(environment, ids);
             OnnxTensor attention = OnnxTensor.createTensor(environment, mask);
             OnnxTensor segment = OnnxTensor.createTensor(environment, type)) {
            Map<String,OnnxTensor> tensors = new HashMap<>();
            tensors.put("input_ids", input);
            tensors.put("attention_mask", attention);
            tensors.put("token_type_ids", segment);
            try (OrtSession.Result result = loaded.run(tensors)) {
                JSONArray scores = new JSONArray();
                for (float[] row : (float[][])result.get(0).getValue()) scores.put(row[0]);
                Log.i("MiVoice", "Ranked " + size + " passages in " + (android.os.SystemClock.elapsedRealtime() - start) + " ms");
                return "rank:" + scores;
            }
        }
    }

    private List<Integer> tokens(String input, int limit) {
        List<Integer> pieces = new ArrayList<>();
        String clean = Normalizer.normalize(input.toLowerCase(Locale.ROOT), Normalizer.Form.NFD)
                .replaceAll("\\p{M}", "").replaceAll("([\\p{P}\\p{S}])", " $1 ");
        for (String word : clean.trim().split("\\s+")) {
            if (word.isEmpty()) continue;
            List<Integer> current = new ArrayList<>();
            int start = 0;
            while (start < word.length() && word.length() <= 100) {
                int end = word.length();
                Integer value = null;
                while (end > start && value == null) {
                    value = vocab.get((start == 0 ? "" : "##") + word.substring(start, end));
                    if (value == null) end--;
                }
                if (value == null) break;
                current.add(value);
                start = end;
            }
            if (start != word.length()) current = Collections.singletonList(vocab.get("[UNK]"));
            for (int piece : current) {
                if (pieces.size() >= limit) return pieces;
                pieces.add(piece);
            }
        }
        return pieces;
    }
}
