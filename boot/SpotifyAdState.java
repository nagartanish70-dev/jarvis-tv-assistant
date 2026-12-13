package local.mitv.voice;

import java.util.Locale;
import java.util.regex.Pattern;

final class SpotifyAdState {
    private static final Pattern AD_LABEL=Pattern.compile(
        "^(?:advertisements?|ad break|ad(?:vertisement)? [1-9] of [1-9]|"
            + "your (?:music|song|track) will resume after (?:this|the) (?:ad|advertisement)s?)$");
    private int clearPolls = 2;
    private boolean seenAd;

    static boolean isAdLabel(String text) {
        if (text == null) return false;
        String normalized=text.trim().toLowerCase(Locale.ROOT).replaceAll("[.:!?]+$", "");
        return AD_LABEL.matcher(normalized).matches();
    }

    // Unknown windows do not count as the end of a commercial.
    boolean shouldWait(boolean spotifyVisible, boolean advertisement) {
        if (advertisement) {
            seenAd = true;
            clearPolls = 0;
        } else if (spotifyVisible && clearPolls < 2) {
            clearPolls++;
        }
        return clearPolls < 2;
    }

    boolean hadAd() { return seenAd; }
}
