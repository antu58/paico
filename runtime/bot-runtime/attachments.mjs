// The API admits at most five files of 20 MiB each. Base64 adds 4/3
// overhead; retain the previous 8 MiB budget for message, skills and metadata.
const MiB = 1024 * 1024;
export const maxImageBytes = 20 * MiB;
export const maxImages = 5;
export const maxImageDataLength = 4 * Math.ceil(maxImageBytes / 3);
export const maxMessageBody = 8 * MiB;
export const maxChatBody = maxMessageBody + maxImages * maxImageDataLength;

const imageMimeTypes = new Set(["image/png", "image/jpeg", "image/webp", "image/gif"]);

export function validatedImages(value) {
  if (value == null) return [];
  if (!Array.isArray(value) || value.length > maxImages) throw new Error("invalid image attachments");
  return value.map(image => {
    if (image?.type !== "image" || !imageMimeTypes.has(image.mimeType)) throw new Error("unsupported image attachment");
    const {data, mimeType} = image;
    if (typeof data !== "string" || !data.length || data.length > maxImageDataLength ||
        data.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(data)) throw new Error("invalid image data");
    const padding = data.endsWith("==") ? 2 : data.endsWith("=") ? 1 : 0;
    if (data.length / 4 * 3 - padding > maxImageBytes) throw new Error("image attachment too large");
    return {type:"image", data, mimeType};
  });
}

export function promptBytes(message, images = []) {
  if (typeof message !== "string") throw new Error("invalid prompt");
  return Buffer.byteLength(message) + images.reduce((total, image) =>
    total + image.data.length + image.mimeType.length + 64, 0);
}