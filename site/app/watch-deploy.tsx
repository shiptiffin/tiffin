"use client";

export function WatchDeploy() {
  return (
    <a
      className="btn btn-quiet"
      href="#deploy-demo"
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        const video = document.querySelector<HTMLVideoElement>("#deploy-demo video");
        // Native controls are available if the browser requires a tap on the player.
        void video?.play().catch(() => {});
      }}
    >
      Watch a 32-second deploy
    </a>
  );
}
