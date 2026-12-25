/** A picture made small enough to send, as base64. The browser turns a phone's photo the right way up; the box cuts it to a square. */
export async function smallPicture(f: File): Promise<string> {
  let image: ImageBitmap;
  try {
    image = await createImageBitmap(f);
  } catch {
    throw new Error("This file isn’t a picture that can be read. Use a PNG, JPEG or WebP image.");
  }
  const scale = Math.min(1, 512 / Math.min(image.width, image.height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.round(image.width * scale);
  canvas.height = Math.round(image.height * scale);
  const at = canvas.getContext("2d")!;
  at.fillStyle = "#fff";
  at.fillRect(0, 0, canvas.width, canvas.height);
  at.drawImage(image, 0, 0, canvas.width, canvas.height);
  image.close();
  return canvas.toDataURL("image/jpeg", 0.9).split(",")[1] ?? "";
}
