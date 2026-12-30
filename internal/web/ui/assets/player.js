import { VideoRTC } from "/vendor/video-rtc.js";

/*
 * NVR live tile built on go2rtc's VideoRTC (MIT). No STUN servers are used:
 * the NVR works completely offline. MSE is supported without extra ports;
 * WebRTC is an opt-in transport that requires UDP/TCP 18555 on the LAN.
 */
class NvrFeed extends VideoRTC {
  constructor() {
    super();
    this.mode = "mse";
    this.media = "video,audio";
    this.background = false;
    this.visibilityThreshold = 0.15;
    this.pcConfig = {
      bundlePolicy: "max-bundle",
      iceServers: [],
      sdpSemantics: "unified-plan",
    };
  }

  oninit() {
    super.oninit();
    this.video.controls = true;
    this.video.playsInline = true;
    this.video.setAttribute("playsinline", "");
    this.video.addEventListener("playing", () => {
      this.dispatchEvent(new CustomEvent("feed-playing"));
    });
    this.video.addEventListener("error", () => {
      this.dispatchEvent(new CustomEvent("feed-video-error"));
    });
  }

  onopen() {
    const modes = super.onopen();
    if (this.ws) {
      this.ws.addEventListener("message", (ev) => {
        if (typeof ev.data !== "string") return;
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === "error") {
            this.dispatchEvent(new CustomEvent("feed-error", { detail: String(msg.value || "ошибка") }));
          }
        } catch {
          /* non-JSON frames are media data */
        }
      });
    }
    return modes;
  }
}

if (!customElements.get("nvr-feed")) {
  customElements.define("nvr-feed", NvrFeed);
}
