package local.mitv.voice;
public final class SpotifyAdStateCheck {
    public static void main(String[] args) {
        SpotifyAdState state = new SpotifyAdState();
        require(!state.shouldWait(true,false), "Normal requests should start immediately.");
        require(state.shouldWait(true,true), "Keep the request pending during an ad.");
        require(state.shouldWait(false,false), "An unavailable screen does not prove the ad ended.");
        require(state.shouldWait(true,false), "One clear observation is not enough.");
        require(state.shouldWait(true,true), "A following ad resets the clear count.");
        require(state.shouldWait(true,false), "Keep waiting for a stable non-ad screen.");
        require(!state.shouldWait(true,false) && state.hadAd(), "Retry only after both clear observations.");
        require(SpotifyAdState.isAdLabel("Ad 1 of 2."), "Numbered advertisement marker.");
        require(!SpotifyAdState.isAdLabel("Adagio"), "Music titles must not be mistaken for ads.");
        System.out.println("Spotify ad wait and recovery checks passed.");
    }
    static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
